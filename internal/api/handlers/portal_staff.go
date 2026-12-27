package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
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
	"github.com/bigjakk/nexara/internal/proxmox"
	"github.com/bigjakk/nexara/internal/safeconv"
)

// portalStaffRead is what the staff view of a machine reads; the transaction has it too.
type portalStaffRead interface {
	GetVMByClusterAndVmid(ctx context.Context, arg db.GetVMByClusterAndVmidParams) (db.Vm, error)
	GetUserByID(ctx context.Context, id uuid.UUID) (db.User, error)
	ListPortalMachineMembersForStaff(ctx context.Context, machineID uuid.UUID) ([]db.ListPortalMachineMembersForStaffRow, error)
	ListRecentPortalRestores(ctx context.Context, arg db.ListRecentPortalRestoresParams) ([]db.ListRecentPortalRestoresRow, error)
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
	portal.ResetTx
	portalStaffRead
	LockActivePortalMachineByGuest(ctx context.Context, arg db.LockActivePortalMachineByGuestParams) (db.PortalMachine, error)
	InsertPortalMachine(ctx context.Context, arg db.InsertPortalMachineParams) error
	UpdatePortalMachineLimits(ctx context.Context, arg db.UpdatePortalMachineLimitsParams) (int64, error)
	SetPortalMachineRestoreLimit(ctx context.Context, arg db.SetPortalMachineRestoreLimitParams) (int64, error)
	SetPortalMachineBackupLimit(ctx context.Context, arg db.SetPortalMachineBackupLimitParams) (int64, error)
	HasOpenPortalRestore(ctx context.Context, machineID uuid.UUID) (bool, error)
	HasPendingPortalMove(ctx context.Context, machineID uuid.UUID) (bool, error)
	RemoveAllPortalMachineMembers(ctx context.Context, machineID uuid.UUID) (int64, error)
	RemovePortalMachineMember(ctx context.Context, arg db.RemovePortalMachineMemberParams) (int64, error)
	PortalAddressIsOnMachine(ctx context.Context, arg db.PortalAddressIsOnMachineParams) (bool, error)
	SuspendPortalMachine(ctx context.Context, id uuid.UUID) (int64, error)
	ResumePortalMachine(ctx context.Context, id uuid.UUID) (int64, error)
	ConfirmPortalMachineIdentity(ctx context.Context, arg db.ConfirmPortalMachineIdentityParams) (int64, error)
	DetachPortalMachineByID(ctx context.Context, id uuid.UUID) (int64, error)
}

// PortalStaffHandler is the staff side of one handed-over machine: hand it over, change
// its owner and limits, suspend, resume, re-anchor, add or remove a person, resend an invite,
// send a password-reset link, detach; and the install-wide list of machines. Every change is one transaction with its
// audit row, and the handover is one with the invite it sends.
type PortalStaffHandler struct {
	q      portalStaffReader
	begin  func(ctx context.Context, fn func(portalStaffTx) error) error
	mailer portal.Mailer // nil: no encryption key, so no mail can go out
	pub    audit.Publisher
	// config reads a container's configuration as Proxmox holds it, pending changes merged in.
	config func(c fiber.Ctx, guest db.Vm) (containerState, error)
	// record writes one audit row once its change has committed: AuditLog, so the row, the event
	// and the syslog copy exist only for a change that happened.
	record func(c fiber.Ctx, clusterID, machineID uuid.UUID, action string, details json.RawMessage)
}

// portalStaffConfigBudget bounds the Proxmox reads of a container's host access, so a slow node
// cannot hold the staff view.
const portalStaffConfigBudget = 5 * time.Second

// containerState is what the risk check reads of a container: its configuration with pending
// changes merged in (which carries the raw lxc lines), and the pending rows with the values now and
// queued.
type containerState struct {
	Config  proxmox.VMConfig
	Pending []proxmox.GuestPendingEntry
}

// NewPortalStaffHandler creates the handler. mailer may be nil. encryptionKey opens the cluster's
// token for the container configuration read; without one that read fails and so does a handover.
func NewPortalStaffHandler(pool *pgxpool.Pool, queries *db.Queries, eventPub *events.Publisher, mailer portal.Mailer, encryptionKey string) *PortalStaffHandler {
	h := &PortalStaffHandler{q: queries, mailer: mailer}
	guests := &portalGuestBackend{queries: queries, encryptionKey: encryptionKey, eventPub: eventPub}
	h.config = func(c fiber.Ctx, guest db.Vm) (containerState, error) {
		node, _, px, err := guests.resolve(c, guest)
		if err != nil {
			return containerState{}, err
		}
		ctx, cancel := context.WithTimeout(c.Context(), portalStaffConfigBudget)
		defer cancel()
		cfg, err := px.GetCTConfig(ctx, node.Name, int(guest.Vmid))
		if err != nil {
			return containerState{}, err
		}
		// The merged view drops what is queued for deletion, and a running container keeps a
		// mount or device deleted that way until it restarts: the pending rows still show it.
		rows, err := px.GetGuestPending(ctx, node.Name, "lxc", int(guest.Vmid))
		if err != nil {
			return containerState{}, err
		}
		return containerState{Config: cfg, Pending: rows}, nil
	}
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
	RestoreLimit    int       `json:"restore_limit"`
	// DeniedPermissions is what staff turned off for everyone on the machine, its owner included.
	DeniedPermissions []string `json:"denied_permissions"`
	// BackupLimit is the customer-made backups kept; the schedule is the customer's (read-only here), in UTC,
	// weekday 0 being Sunday, BackupNextAt null when it is off.
	BackupLimit    int     `json:"backup_limit"`
	BackupSchedule string  `json:"backup_schedule"`
	BackupWeekday  int     `json:"backup_weekday"`
	BackupHour     int     `json:"backup_hour"`
	BackupNextAt   *string `json:"backup_next_at"`
	// RestoreAttentionAt is when a restore left the machine needing staff (null when none does).
	RestoreAttentionAt *string `json:"restore_attention_at"`
	// TenureStartedAt is when the current owner got the machine: an older backup can hold an earlier owner's files.
	TenureStartedAt string `json:"tenure_started_at"`
	CreatedAt       string `json:"created_at"`
}

// staffRestoreJSON is one of a machine's last restores as staff see it (the volume id is theirs).
type staffRestoreJSON struct {
	ID         uuid.UUID `json:"id"`
	State      string    `json:"state"`
	Outcome    string    `json:"outcome"`
	BackupTime string    `json:"backup_time"`
	CreatedAt  string    `json:"created_at"`
	FinishedAt *string   `json:"finished_at"`
	// Only for a caller who may view the cluster's storage: the backup, and the storage a container was on before.
	Volid   string `json:"volid,omitempty"`
	Storage string `json:"storage,omitempty"`
}

// staffRecentRestores is how many of a machine's restores the staff view lists.
const staffRecentRestores = 5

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
	HandedOver bool               `json:"handed_over"`
	Machine    staffMachineJSON   `json:"machine"`
	Identity   staffIdentityJSON  `json:"identity"`
	Owner      staffOwnerJSON     `json:"owner"`
	People     []staffPersonJSON  `json:"people"`
	Restores   []staffRestoreJSON `json:"restores"`        // the last restores, newest first
	Mail       string             `json:"mail,omitempty"`  // only on the answer to a PUT
	Risks      *[]string          `json:"risks,omitempty"` // a container's host-level access; absent for a VM or when unreadable
}

type staffNotHandedOverJSON struct {
	HandedOver bool `json:"handed_over"`
	Defaults   struct {
		SnapshotLimit     int      `json:"snapshot_limit"`
		PeopleLimit       int      `json:"people_limit"`
		MemorySnapshots   bool     `json:"memory_snapshots"`
		RestoreLimit      int      `json:"restore_limit"`
		BackupLimit       int      `json:"backup_limit"`
		DeniedPermissions []string `json:"denied_permissions"`
	} `json:"defaults"`
	Risks *[]string `json:"risks,omitempty"`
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

// portalMachineName is the name a list shows staff for a machine: its guest's own when the guest on
// the VMID is of the record's kind, else the name stored at handover. The lists check view on the
// record's kind, and a guest of the other kind on the VMID is not this machine.
func portalMachineName(guestType string, rowType pgtype.Text, guestName, displayName string) string {
	if rowType.Valid && rowType.String == guestType {
		return guestName
	}
	return displayName
}

func guestOf(vm *db.Vm) *portal.Guest {
	if vm == nil {
		return nil
	}
	return portal.GuestOf(*vm)
}

// identityOf is what the identity check reads of a record and its restores, newest first.
func identityOf(m db.PortalMachine, restores []db.ListRecentPortalRestoresRow) portal.Record {
	rec := portal.Record{
		PveUID: m.PveUid, GuestFirstSeen: m.GuestFirstSeen, GuestType: m.GuestType,
		ReviewNeeded: m.ReviewNeededAt.Valid, RestoreFlagged: m.RestoreAttentionAt.Valid,
	}
	if len(restores) > 0 {
		state := restores[0].State
		rec.RestoreOpen, rec.RestoreOutcome = state != "" && state != "done" && state != "failed", restores[0].Outcome
	}
	return rec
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
	out := staffPortalJSON{HandedOver: true, People: []staffPersonJSON{}, Restores: []staffRestoreJSON{}}
	out.Machine = staffMachineJSON{
		ID: m.ID, Name: m.DisplayName, Suspended: m.SuspendedAt.Valid,
		SnapshotLimit: int(m.SnapshotLimit), PeopleLimit: int(m.PeopleLimit), MemorySnapshots: m.MemorySnapshots, CreatedAt: m.CreatedAt.Format(time.RFC3339),
		RestoreLimit: int(m.RestoreLimit), BackupLimit: int(m.BackupLimit), BackupSchedule: portalScheduleName(m.BackupSchedule),
		BackupWeekday: int(m.BackupWeekday), BackupHour: int(m.BackupHour), TenureStartedAt: m.TenureStartedAt.UTC().Format(time.RFC3339),
		DeniedPermissions: append([]string{}, m.DeniedPermissions...),
	}
	if m.BackupNextAt.Valid {
		t := m.BackupNextAt.Time.UTC().Format(time.RFC3339)
		out.Machine.BackupNextAt = &t
	}
	if m.RestoreAttentionAt.Valid {
		t := m.RestoreAttentionAt.Time.UTC().Format(time.RFC3339)
		out.Machine.RestoreAttentionAt = &t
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
	restores, err := q.ListRecentPortalRestores(ctx, db.ListRecentPortalRestoresParams{MachineID: m.ID, MaxRows: staffRecentRestores})
	if err != nil {
		return staffPortalJSON{}, fmt.Errorf("read restores: %w", err)
	}
	out.Machine.State = staffMachineState(identityOf(m, restores), guestOf(vm))
	for _, r := range restores {
		item := staffRestoreJSON{
			ID: r.ID, State: r.State, Outcome: r.Outcome, Volid: r.Volid, Storage: r.ContainerStorage,
			BackupTime: r.BackupTime.UTC().Format(time.RFC3339), CreatedAt: r.CreatedAt.UTC().Format(time.RFC3339),
		}
		if r.FinishedAt.Valid {
			t := r.FinishedAt.Time.UTC().Format(time.RFC3339)
			item.FinishedAt = &t
		}
		out.Restores = append(out.Restores, item)
	}
	for _, mu := range members {
		out.People = append(out.People, staffPersonJSON{
			staffOwnerJSON: staffOwnerJSON{UserID: mu.UserID, Email: mu.Email, DisplayName: mu.DisplayName, Status: accountStatus(mu.Pending)},
			Permissions:    portalStrings(portal.Held(false, mu.Permissions, m.DeniedPermissions)), // what they can do now
		})
	}
	return out, nil
}

// trimStaffVolids leaves out the volume ids and storages of the restores unless the caller may view the
// cluster's storage.
func trimStaffVolids(c fiber.Ctx, clusterID uuid.UUID, out *staffPortalJSON) error {
	ok, err := hasClusterPerm(c, "view", "storage", clusterID)
	if err != nil {
		return err
	}
	if !ok {
		for i := range out.Restores {
			out.Restores[i].Volid, out.Restores[i].Storage = "", ""
		}
	}
	return nil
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
	errStaffAlreadyOn       = errors.New("portal: the address is the owner's or a person's on the machine")
	errStaffIdentityChanged = errors.New("portal: the guest on the VMID is not the one reviewed")
	errStaffBadExpectedTime = errors.New("portal: expected_created_at is not a time")
	errStaffConfigUnread    = errors.New("portal: the container's configuration could not be read")
	errStaffRestoreRunning  = errors.New("portal: a restore is running on the machine")
	errStaffMoving          = errors.New("portal: the machine is moving to another cluster")
	errStaffLeftBehind      = errors.New("portal: the guest is locked by a migration")
)

// containerRiskError is a handover refused until the staff member acknowledges what the container
// would give its customer.
type containerRiskError struct{ risks []string }

func (e *containerRiskError) Error() string { return "portal: the container carries host-level access" }

// staffError maps what a change returned to its answer.
func staffError(c fiber.Ctx, err error) error {
	var risk *containerRiskError
	switch {
	case errors.Is(err, errStaffNotHandedOver):
		return fiber.NewError(fiber.StatusNotFound, "This guest is not handed over")
	case errors.Is(err, errStaffGuestMissing):
		return fiber.NewError(fiber.StatusNotFound, "Guest not found in this cluster")
	case errors.Is(err, errStaffNoPerson):
		return fiber.NewError(fiber.StatusNotFound, "That person is not on this machine")
	case errors.Is(err, errStaffTemplate):
		return portalFail(c, fiber.StatusConflict, "guest_is_template", "A template cannot be handed over.", nil)
	case errors.Is(err, errStaffConflict), errors.Is(err, portal.ErrNoAccess), errors.Is(err, portal.ErrInviteeChanged):
		return portalFail(c, fiber.StatusConflict, "conflict", "The machine changed while this request ran. Reload and try again.", nil)
	case errors.Is(err, errStaffRestoreRunning):
		return portalFail(c, fiber.StatusConflict, "restore_running", "A restore is running on this machine: change the owner when it has finished.", nil)
	case errors.Is(err, errStaffMoving):
		return portalFail(c, fiber.StatusConflict, "machine_moving", "This machine is moving to another cluster. Try again when the move is done.", nil)
	case errors.Is(err, errStaffLeftBehind):
		return portalFail(c, fiber.StatusConflict, "guest_migrating", "This guest is locked by a migration: it may be the copy a migration left behind. Confirm it when the lock is gone, or hand the machine over where it runs now.", nil)
	case errors.Is(err, errStaffNotInReview):
		return portalFail(c, fiber.StatusConflict, "not_in_review", "This machine is not waiting for a confirmation.", nil)
	case errors.Is(err, errStaffIdentityChanged):
		return portalFail(c, fiber.StatusConflict, "identity_changed", "The guest on this VMID is not the one you reviewed. Reload and compare again.", nil)
	case errors.Is(err, errStaffNotInvited):
		return portalFail(c, fiber.StatusConflict, "not_invited", "This person has already set a password.", nil)
	case errors.Is(err, portal.ErrResetPending):
		return portalFail(c, fiber.StatusConflict, "no_password_yet", "This person has not set a password yet: resend the invite instead.", nil)
	case errors.Is(err, portal.ErrResetRateLimited):
		return portalFail(c, fiber.StatusTooManyRequests, "too_many_reset_links", "This person was sent enough password reset links in the last hour. Try again later.", nil)
	case errors.Is(err, portal.ErrResetNotCustomer):
		return portalFail(c, fiber.StatusConflict, "not_customer_account", "This account's password is not reset from the portal: "+
			"it holds a role, signs in through a directory or single sign-on, or is deactivated.", nil)
	case errors.Is(err, errStaffIsOwner):
		return portalFail(c, fiber.StatusConflict, "is_owner", "This person owns the machine: change the owner instead.", nil)
	case errors.Is(err, errStaffAlreadyOn):
		return portalFail(c, fiber.StatusConflict, "already_member", "That person already has access to this machine.", nil)
	case errors.Is(err, errStaffBadExpectedTime):
		return portalFail(c, fiber.StatusUnprocessableEntity, "invalid_request", "Some of the fields are not valid.",
			map[string]string{"expected_created_at": "must be a time like 2026-01-02T03:04:05Z"})
	case errors.Is(err, errStaffConfigUnread):
		return fiber.NewError(fiber.StatusServiceUnavailable, "The container's configuration could not be read, so it cannot be checked for host access. Try again.")
	case errors.As(err, &risk):
		return c.Status(fiber.StatusUnprocessableEntity).JSON(fiber.Map{
			"error":   "container_risks",
			"message": "This container would give its customer a path to the node. Acknowledge it to hand the container over anyway.",
			"risks":   risk.risks,
		})
	case errors.Is(err, errStaffNeedOwner):
		return portalFail(c, fiber.StatusUnprocessableEntity, "invalid_request", "Some of the fields are not valid.",
			map[string]string{"owner_email": "is required to hand a machine over"})
	case errors.Is(err, portal.ErrInvitesNotSetUp):
		return portalInvitesNotSetUp(c)
	case errors.Is(err, portal.ErrInvalidInvite):
		return portalFail(c, fiber.StatusUnprocessableEntity, "invalid_request", "Some of the fields are not valid.",
			map[string]string{"owner_email": "cannot be used for a portal account"})
	case errors.Is(err, portal.ErrTooManyPeople): // staff count toward the limit too
		return portalFail(c, fiber.StatusConflict, "too_many_people", "This machine has as many people as People allowed: raise it first.", nil)
	case errors.Is(err, portal.ErrInviteRateLimited):
		return portalFail(c, fiber.StatusTooManyRequests, "too_many_invites", "Too many invites in the last hour. Try again later.", nil)
	}
	return InternalError(err, "The change could not be made")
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

// The risks a container carries to its customer, as fixed codes.
const (
	riskPrivileged = "privileged"
	riskHostMount  = "host_mount"
	riskDevice     = "device"
	riskRawLXC     = "raw_lxc"
)

var (
	mpKeyRE  = regexp.MustCompile(`^mp\d+$`)
	devKeyRE = regexp.MustCompile(`^dev\d+$`)
)

// ociLXCKeys are the raw lines PVE itself writes for an OCI application container (pve-container
// Create.pm); none of them reaches the host. Nothing broader is exempt: a hand-written lxc.* line may
// run as root on the node.
var ociLXCKeys = []string{"lxc.init.uid", "lxc.init.gid", "lxc.init.groups", "lxc.init.cwd", "lxc.signal.halt"}

// volumeOf is the volume of a mount point or rootfs value.
func volumeOf(value string) string {
	volume, _ := portal.ContainerVolume(value)
	return volume
}

// containerRisks reads a container for what gives root inside it a path to the node: a privileged
// container (no unprivileged=1: absent means privileged), a mount point or rootfs whose volume is a
// host path, a passed-through device, and raw lxc.* lines PVE does not write itself. Every mpN, devN
// and rootfs is read as it is now and as it is queued, since a deletion queued on a running
// container has not happened yet.
func containerRisks(st containerState) []string {
	cfg := st.Config
	risks := []string{}
	if fmt.Sprint(cfg["unprivileged"]) != "1" && cfg["unprivileged"] != true {
		risks = append(risks, riskPrivileged)
	}
	var hostMount, device bool
	look := func(key, value string, present bool) {
		switch {
		case key == "rootfs" || mpKeyRE.MatchString(key):
			hostMount = hostMount || strings.HasPrefix(volumeOf(value), "/")
		case devKeyRE.MatchString(key):
			device = device || present
		}
	}
	for k, v := range cfg {
		look(k, fmt.Sprint(v), true)
	}
	for _, row := range st.Pending {
		if row.Value != nil {
			look(row.Key, string(*row.Value), true)
		}
		if row.Pending != nil {
			look(row.Key, string(*row.Pending), true)
		}
	}
	if hostMount {
		risks = append(risks, riskHostMount)
	}
	if device {
		risks = append(risks, riskDevice)
	}
	if raw, present := cfg["lxc"]; present {
		lines, ok := raw.([]any)
		if !ok || slices.ContainsFunc(lines, func(entry any) bool {
			pair, ok := entry.([]any)
			if !ok || len(pair) != 2 {
				return true
			}
			key, _ := pair[0].(string)
			return !slices.Contains(ociLXCKeys, key)
		}) {
			risks = append(risks, riskRawLXC)
		}
	}
	return risks
}

// risksOf is the container's risks now. A VM has none; a configuration that cannot be read is
// errStaffConfigUnread (fail closed).
func (h *PortalStaffHandler) risksOf(c fiber.Ctx, guest db.Vm) ([]string, error) {
	if guest.Type != "lxc" || guest.Template {
		return nil, nil
	}
	if h.config == nil {
		return nil, errStaffConfigUnread
	}
	st, err := h.config(c, guest)
	if err != nil {
		slog.Warn("portal staff: reading the container's configuration failed", "error", err)
		return nil, errStaffConfigUnread
	}
	return containerRisks(st), nil
}

// acknowledgedRisks is the risks a handover goes ahead with: none, or those the staff member
// acknowledged; otherwise it is a refusal.
func (h *PortalStaffHandler) acknowledgedRisks(c fiber.Ctx, guest db.Vm, acknowledge bool) ([]string, error) {
	risks, err := h.risksOf(c, guest)
	if err != nil || len(risks) == 0 {
		return nil, err
	}
	if !acknowledge {
		return nil, &containerRiskError{risks: risks}
	}
	return risks, nil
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
// the guest or the record that names it, and on the record's too (requireRecordView).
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
	if err := requireRecordView(c, sc.clusterID, rec, kind); err != nil {
		return err
	}
	if rec == nil {
		d, derr := portal.LoadDefaults(c.Context(), h.q)
		if derr != nil {
			return staffError(c, derr)
		}
		var out staffNotHandedOverJSON
		out.Defaults.SnapshotLimit, out.Defaults.PeopleLimit, out.Defaults.MemorySnapshots = d.SnapshotLimit, d.PeopleLimit, d.MemorySnapshots
		out.Defaults.RestoreLimit, out.Defaults.BackupLimit = d.RestoreLimit, d.BackupLimit
		out.Defaults.DeniedPermissions = portalStrings(d.DeniedPermissions)
		out.Risks = h.risksForView(c, sc)
		return c.JSON(out)
	}
	out, err := portalStaffView(c.Context(), h.q, m)
	if err == nil {
		err = trimStaffVolids(c, sc.clusterID, &out)
	}
	if err != nil {
		return staffError(c, err)
	}
	out.Risks = h.risksForView(c, sc)
	return c.JSON(out)
}

// requireRecordView is the check of a staff answer that shows a record. Its people and name are its
// kind's, as the staff list shows them, so a guest of the other kind now on the VMID (reused outside
// Nexara, before the identity check detaches the record) does not open them to a caller who may view
// only that guest's kind.
func requireRecordView(c fiber.Ctx, clusterID uuid.UUID, rec *db.PortalMachine, guestKindNow string) error {
	if rec == nil || guestKind(rec.GuestType) == guestKindNow {
		return nil
	}
	return requireMachineView(c, clusterID, *rec)
}

// requireMachineView is the rule every staff action on a handed-over machine follows: the caller may
// view the machine's kind in its cluster, as the staff lists show it to them, whatever guest holds the
// VMID now. Without it a caller who may view only VMs could act on a container's machine by its VMID.
func requireMachineView(c fiber.Ctx, clusterID uuid.UUID, rec db.PortalMachine) error {
	kind := guestKind(rec.GuestType)
	return requireGuestActionPerm(c, "view", kind, clusterID, "A "+kind+"'s portal")
}

// riskGuest is the guest row the risk check reads. A container with no row is gone from the VMID:
// there is nothing to check or to give, and no retry brings a configuration to read
// (errStaffIdentityChanged). A VM needs no check, and a database error is an error.
func (h *PortalStaffHandler) riskGuest(ctx context.Context, sc *staffCall, kind string) (vm db.Vm, ok bool, err error) {
	vm, err = h.q.GetVMByClusterAndVmid(ctx, db.GetVMByClusterAndVmidParams{ClusterID: sc.clusterID, Vmid: sc.vmid})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		if kind == "container" {
			return vm, false, errStaffIdentityChanged
		}
		return vm, false, nil
	case err != nil:
		return vm, false, fmt.Errorf("read guest: %w", err)
	}
	return vm, true, nil
}

// risksForView is the container's risks for the staff view: nil (left out) for a VM, a missing guest
// or a configuration that cannot be read, since the view must not fail on it.
func (h *PortalStaffHandler) risksForView(c fiber.Ctx, sc *staffCall) *[]string {
	vm, err := h.q.GetVMByClusterAndVmid(c.Context(), db.GetVMByClusterAndVmidParams{ClusterID: sc.clusterID, Vmid: sc.vmid})
	if err != nil {
		return nil
	}
	risks, err := h.risksOf(c, vm)
	if err != nil || risks == nil {
		return nil
	}
	return &risks
}

// handover is what Put asks of the transaction.
type handover struct {
	machineID  uuid.UUID // the existing record's, or the id a new one will get
	isNew      bool
	kind       string // the guest's kind the caller was checked for
	ownerEmail string
	limit      *int32
	restore    *int32 // the own-backup restores a day
	backup     *int32 // the customer-made backups kept
	people     *int32
	memory     *bool
	denied     []string // what is turned off for the machine's people; nil: not sent
	defaults   portal.Defaults
	acked      []string // the container risks the caller acknowledged
	riskRead   bool     // the container's risks were read for an owner change or handover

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
		denied := portalStrings(ho.defaults.DeniedPermissions)
		if ho.denied != nil {
			denied = ho.denied
		}
		// The caller is the owner until the invite sets the real one, in this same transaction.
		if err := tx.InsertPortalMachine(ctx, db.InsertPortalMachineParams{
			ID: ho.machineID, ClusterID: sc.clusterID, Vmid: sc.vmid, GuestType: vm.Type, PveUid: vm.Uid,
			GuestFirstSeen: vm.CreatedAt, OwnerID: pgtype.UUID{Bytes: sc.caller, Valid: true},
			SnapshotLimit: limit, PeopleLimit: people, MemorySnapshots: memory, DeniedPermissions: denied, DisplayName: portal.GuestDisplayName(vm.Name),
			CreatedBy: pgtype.UUID{Bytes: sc.caller, Valid: true},
		}); err != nil {
			return false, fmt.Errorf("insert machine: %w", err)
		}
		restore := int32(ho.defaults.RestoreLimit) //nolint:gosec // 0..10, checked by LoadDefaults
		if ho.restore != nil {
			restore = *ho.restore
		}
		if _, err := tx.SetPortalMachineRestoreLimit(ctx, db.SetPortalMachineRestoreLimitParams{ID: ho.machineID, RestoreLimit: restore}); err != nil {
			return false, fmt.Errorf("set restore limit: %w", err)
		}
		backup := int32(ho.defaults.BackupLimit) //nolint:gosec // 0..20, checked by LoadDefaults
		if ho.backup != nil {
			backup = *ho.backup
		}
		if _, err := tx.SetPortalMachineBackupLimit(ctx, db.SetPortalMachineBackupLimitParams{ID: ho.machineID, BackupLimit: backup}); err != nil {
			return false, fmt.Errorf("set backup limit: %w", err)
		}
		extra := map[string]any{"snapshot_limit": limit, "people_limit": people, "memory_snapshots": memory, "restore_limit": restore, "backup_limit": backup, "denied_permissions": denied}
		withAcknowledged(extra, ho.acked)
		sc.owe(ho.machineID, "portal_handover", extra)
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
			if err := refuseWhileMoving(ctx, tx, rec.ID); err != nil {
				return false, err
			}
			if ho.kind == "container" && !ho.riskRead {
				return false, errStaffConflict // the owner changed since the risks were read
			}
			// The restore's answers go to whoever owns the machine when it finishes: not while one runs.
			open, err := tx.HasOpenPortalRestore(ctx, rec.ID)
			if err != nil {
				return false, fmt.Errorf("read restores: %w", err)
			}
			if open {
				return false, errStaffRestoreRunning
			}
			// A new owner starts with nobody: the old owner's people go with them.
			if _, err := tx.RemoveAllPortalMachineMembers(ctx, rec.ID); err != nil {
				return false, fmt.Errorf("remove people: %w", err)
			}
			previous := ""
			if rec.OwnerID.Valid {
				previous = uuid.UUID(rec.OwnerID.Bytes).String()
			}
			extra := map[string]any{"previous_owner_id": previous}
			withAcknowledged(extra, ho.acked)
			sc.owe(rec.ID, "portal_owner_change", extra)
			invite = true
		}
	}
	if ho.limit != nil || ho.people != nil || ho.memory != nil || ho.restore != nil || ho.backup != nil || ho.denied != nil {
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
		if ho.denied != nil {
			arg.DeniedPermissions = ho.denied
			extra["denied_permissions"] = ho.denied
		}
		n, err := tx.UpdatePortalMachineLimits(ctx, arg)
		if err != nil {
			return false, fmt.Errorf("update limits: %w", err)
		}
		if n == 0 {
			return false, errStaffConflict
		}
		if ho.restore != nil {
			if n, err = tx.SetPortalMachineRestoreLimit(ctx, db.SetPortalMachineRestoreLimitParams{ID: rec.ID, RestoreLimit: *ho.restore}); err != nil {
				return false, fmt.Errorf("set restore limit: %w", err)
			}
			if n == 0 {
				return false, errStaffConflict
			}
			extra["restore_limit"] = *ho.restore
		}
		if ho.backup != nil {
			if n, err = tx.SetPortalMachineBackupLimit(ctx, db.SetPortalMachineBackupLimitParams{ID: rec.ID, BackupLimit: *ho.backup}); err != nil {
				return false, fmt.Errorf("set backup limit: %w", err)
			}
			if n == 0 {
				return false, errStaffConflict
			}
			extra["backup_limit"] = *ho.backup
		}
		sc.owe(rec.ID, "portal_limits_update", extra)
	}
	ho.invited = invite
	return invite, nil
}

func withAcknowledged(extra map[string]any, acked []string) {
	if len(acked) > 0 {
		extra["acknowledged_risks"] = acked
	}
}

// refuseWhileMoving: who is on a machine is not changed while it moves to another cluster.
// Asked under the record's lock.
func refuseWhileMoving(ctx context.Context, tx portalStaffTx, machineID uuid.UUID) error {
	moving, err := tx.HasPendingPortalMove(ctx, machineID)
	if err != nil {
		return fmt.Errorf("read the move: %w", err)
	}
	if moving {
		return errStaffMoving
	}
	return nil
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
	if v, ok := p.OptInt("restore_limit"); ok {
		if v < 0 || v > portal.MaxRestoreLimit {
			problems["restore_limit"] = fmt.Sprintf("must be a whole number from 0 to %d", portal.MaxRestoreLimit)
		} else {
			n := int32(v) //nolint:gosec // 0..10, checked above
			ho.restore = &n
		}
	}
	if v, ok := p.OptInt("backup_limit"); ok {
		if v < 0 || v > portal.MaxBackupLimit {
			problems["backup_limit"] = fmt.Sprintf("must be a whole number from 0 to %d", portal.MaxBackupLimit)
		} else {
			n := int32(v) //nolint:gosec // 0..20, checked above
			ho.backup = &n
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
	if p.Has("denied_permissions") {
		off, err := portal.NormalizeDenied(portalPermissions(p.Strings("denied_permissions")))
		if err != nil {
			problems["denied_permissions"] = "must be portal permissions"
		} else {
			ho.denied = portalStrings(off) // never nil: an empty list turns everything back on
		}
	}
	ctx := c.Context()
	existing, err := h.q.GetActivePortalMachineByGuest(ctx, db.GetActivePortalMachineByGuestParams{ClusterID: sc.clusterID, Vmid: sc.vmid})
	var rec *db.PortalMachine
	switch {
	case errors.Is(err, pgx.ErrNoRows):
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
	// Every change through here (the owner, any limit) needs what a handover needs: the caller sees
	// the guest, and nobody grants through the portal what they do not hold.
	if err := requireHandoverPerms(c, sc.clusterID, kind, handoverNeeds...); err != nil {
		return err
	}
	// The answer shows the record, and a limit changes it.
	if err := requireRecordView(c, sc.clusterID, rec, kind); err != nil {
		return err
	}
	// The caller's own mistakes are answered only to a caller who may do this at all.
	if len(problems) > 0 {
		return portalFail(c, fiber.StatusUnprocessableEntity, "invalid_request", "Some of the fields are not valid.", problems)
	}
	if ho.isNew && ho.ownerEmail == "" {
		return staffError(c, errStaffNeedOwner)
	}
	// A first handover and a new owner take the container's risks to a customer: read before the
	// transaction, since the read is a call to Proxmox.
	if ho.isNew || ho.ownerEmail != "" {
		change := ho.isNew
		if !change {
			if change, err = h.ownerDiffers(ctx, h.q, *rec, ho.ownerEmail); err != nil {
				return staffError(c, err)
			}
		}
		if change {
			vm, ok, err := h.riskGuest(ctx, sc, kind)
			if err != nil {
				return staffError(c, err)
			}
			if ok {
				ack, _ := p.OptBool("acknowledge_risks")
				if ho.acked, err = h.acknowledgedRisks(c, vm, ack); err != nil {
					return staffError(c, err)
				}
			}
			ho.riskRead = true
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
	if err == nil {
		err = trimStaffVolids(c, sc.clusterID, &out)
	}
	if err != nil {
		return staffError(c, err)
	}
	out.Mail = mail
	return c.JSON(out)
}

// change runs one staff action on the guest's active record: read and checked first (view on the
// machine's kind, requireMachineView), then locked and acted on in one transaction, which refuses a
// record other than the one checked; its audit rows are written once that has committed, answered 204.
// pre, when set, runs after the check with the record read (nil when there is none) and may refuse.
func (h *PortalStaffHandler) change(c fiber.Ctx, p *apischema.Params,
	pre func(c fiber.Ctx, sc *staffCall, rec *db.PortalMachine) error,
	act func(ctx context.Context, tx portalStaffTx, sc *staffCall, rec db.PortalMachine) error) error {
	return h.changeThen(c, p, pre, act, func() error { return c.SendStatus(fiber.StatusNoContent) })
}

// changeThen is change with its own answer, written once the change has committed and its audit
// rows are written.
func (h *PortalStaffHandler) changeThen(c fiber.Ctx, p *apischema.Params,
	pre func(c fiber.Ctx, sc *staffCall, rec *db.PortalMachine) error,
	act func(ctx context.Context, tx portalStaffTx, sc *staffCall, rec db.PortalMachine) error,
	answer func() error) error {
	sc, err := h.newCall(c, p)
	if err != nil {
		return err
	}
	ctx := c.Context()
	existing, err := h.q.GetActivePortalMachineByGuest(ctx, db.GetActivePortalMachineByGuestParams{ClusterID: sc.clusterID, Vmid: sc.vmid})
	var rec *db.PortalMachine
	switch {
	case err == nil:
		rec = &existing
		// Checked before the transaction opens: RBAC is not asked while it holds a connection.
		if err := requireMachineView(c, sc.clusterID, existing); err != nil {
			return err
		}
	case !errors.Is(err, pgx.ErrNoRows):
		return staffError(c, err)
	}
	if pre != nil {
		if err := pre(c, sc, rec); err != nil {
			var refused *fiber.Error
			if errors.As(err, &refused) {
				return err
			}
			return staffError(c, err)
		}
	}
	if err := h.begin(ctx, func(tx portalStaffTx) error {
		sc.rows = nil
		locked, err := tx.LockActivePortalMachineByGuest(ctx, db.LockActivePortalMachineByGuestParams{ClusterID: sc.clusterID, Vmid: sc.vmid})
		if errors.Is(err, pgx.ErrNoRows) {
			return errStaffNotHandedOver
		}
		if err != nil {
			return fmt.Errorf("lock machine: %w", err)
		}
		if rec == nil || locked.ID != rec.ID {
			return errStaffConflict // handed over again since it was checked
		}
		return act(ctx, tx, sc, locked)
	}); err != nil {
		return staffError(c, err)
	}
	h.flush(c, sc)
	return answer()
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
	checkedKind := "" // the kind the caller was checked for; "" when there was no guest to check
	var acked []string
	acknowledge, _ := p.OptBool("acknowledge_risks")
	pre := func(c fiber.Ctx, sc *staffCall, rec *db.PortalMachine) error {
		kind, found, err := h.guestKindOf(c.Context(), sc, rec)
		if err != nil {
			return err
		}
		if !found {
			return nil // the transaction answers: nothing is handed over
		}
		checkedKind = kind
		if err := requireHandoverPerms(c, sc.clusterID, kind, handoverNeeds...); err != nil {
			return err
		}
		if perr != nil {
			return errStaffBadExpectedTime // only to a caller who may confirm at all
		}
		// Confirming gives the owner this guest, container risks included.
		vm, ok, err := h.riskGuest(c.Context(), sc, kind)
		if err != nil {
			return err // change answers it: staffError writes the response and returns nil
		}
		if ok && vm.Uid == expectedUID && guestKind(vm.Type) == kind { // else the transaction answers identity_changed
			if acked, err = h.acknowledgedRisks(c, vm, acknowledge); err != nil {
				return err
			}
		}
		return nil
	}
	return h.change(c, p, pre, func(ctx context.Context, tx portalStaffTx, sc *staffCall, rec db.PortalMachine) error {
		vm, err := tx.GetVMByClusterAndVmid(ctx, db.GetVMByClusterAndVmidParams{ClusterID: sc.clusterID, Vmid: sc.vmid})
		if errors.Is(err, pgx.ErrNoRows) {
			return errStaffIdentityChanged
		}
		if err != nil {
			return fmt.Errorf("read guest: %w", err)
		}
		if err := refuseWhileMoving(ctx, tx, rec.ID); err != nil {
			return err
		}
		// The kind is read again here: the guest may have been replaced by one of the other
		// kind since the permission check, and the caller was checked for the first only.
		if vm.Template || vm.Type != rec.GuestType || guestKind(vm.Type) != checkedKind || vm.Uid != expectedUID || !vm.CreatedAt.Equal(expectedAt) {
			return errStaffIdentityChanged
		}
		// The copy a migration left behind keeps its lock: it is not the customer's machine.
		if vm.LockState == "migrate" {
			return errStaffLeftBehind
		}
		restores, err := tx.ListRecentPortalRestores(ctx, db.ListRecentPortalRestoresParams{MachineID: rec.ID, MaxRows: 1})
		if err != nil {
			return fmt.Errorf("read the restores: %w", err)
		}
		// The decided state, not the stored review time: the check marks a record on its next use.
		if portal.Decide(identityOf(rec, restores), guestOf(&vm)).State != portal.ReviewNeeded {
			return errStaffNotInReview
		}
		n, err := tx.ConfirmPortalMachineIdentity(ctx, db.ConfirmPortalMachineIdentityParams{ID: rec.ID, PveUid: vm.Uid, GuestFirstSeen: vm.CreatedAt})
		if err != nil {
			return fmt.Errorf("confirm identity: %w", err)
		}
		if n == 0 {
			return errStaffConflict
		}
		extra := map[string]any{"uid": vm.Uid, "created_at": vm.CreatedAt.Format(time.RFC3339Nano)}
		withAcknowledged(extra, acked)
		sc.owe(rec.ID, "portal_identity_confirmed", extra)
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

// AddPerson handles POST …/portal/users: staff add a person with the permissions given, through the
// invite an owner's goes through (portal.Invite, people limit included), in the transaction that holds
// the record. It needs what a handover needs on the machine's kind: nobody grants through the portal
// what they do not hold.
func (h *PortalStaffHandler) AddPerson(c fiber.Ctx, p *apischema.Params) error {
	sc, err := h.newCall(c, p)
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
	kind := guestKind(rec.GuestType)
	if err := requireHandoverPerms(c, sc.clusterID, kind, handoverNeeds...); err != nil {
		return err
	}
	expectedOwner, err := parseParamUUID(p.String("expected_owner_id"))
	if err != nil {
		return err
	}
	// The caller's own mistakes are answered only to a caller who may do this at all.
	problems := map[string]string{}
	email, err := portal.ParseInviteAddress(p.String("email"))
	if err != nil {
		problems["email"] = "must be an email address"
	}
	perms, err := permissionsOf(p)
	if err != nil {
		problems["permissions"] = "must be portal permissions"
	} else if !portal.MayGrant(portal.Held(true, nil, rec.DeniedPermissions), perms) {
		problems["permissions"] = "includes one that is turned off for this machine"
	}
	if len(problems) > 0 {
		return portalFail(c, fiber.StatusUnprocessableEntity, "invalid_request", "Some of the fields are not valid.", problems)
	}
	if h.mailer == nil {
		return staffError(c, portal.ErrInvitesNotSetUp)
	}
	// The console of a container with host-level access is a path to the node, which a handover asks
	// about first: so does giving it to one more person. Read before the transaction (a Proxmox call).
	var acked []string
	if kind == "container" && slices.Contains(perms, portal.ControlConsole) {
		vm, ok, err := h.riskGuest(ctx, sc, kind)
		if err != nil {
			return staffError(c, err)
		}
		if ok {
			ack, _ := p.OptBool("acknowledge_risks")
			if acked, err = h.acknowledgedRisks(c, vm, ack); err != nil {
				return staffError(c, err)
			}
		}
	}
	res, err := portal.Invite(ctx, h.inviteDeps(func(ctx context.Context, tx portalStaffTx) (bool, error) {
		locked, err := tx.LockActivePortalMachineByGuest(ctx, db.LockActivePortalMachineByGuestParams{ClusterID: sc.clusterID, Vmid: sc.vmid})
		if errors.Is(err, pgx.ErrNoRows) || err == nil && locked.ID != rec.ID {
			return false, errStaffConflict
		}
		if err != nil {
			return false, fmt.Errorf("lock machine: %w", err)
		}
		// A new owner starts with nobody: a person meant for the owner the caller saw is not added to the next one's.
		if !locked.OwnerID.Valid || uuid.UUID(locked.OwnerID.Bytes) != expectedOwner {
			return false, errStaffConflict
		}
		// An invite of someone already there edits nobody and would only mail them again.
		on, err := tx.PortalAddressIsOnMachine(ctx, db.PortalAddressIsOnMachineParams{MachineID: rec.ID, Email: email})
		if err != nil {
			return false, fmt.Errorf("check address: %w", err)
		}
		if on {
			return false, errStaffAlreadyOn
		}
		if err := refuseWhileMoving(ctx, tx, rec.ID); err != nil {
			return false, err
		}
		return true, nil
	}), portal.InviteRequest{
		InviterID: sc.caller, InviterIsStaff: true, MachineID: rec.ID, Email: email, Role: portal.RoleMember, Permissions: perms,
	})
	if errors.Is(err, portal.ErrInvalidInvite) {
		return portalFail(c, fiber.StatusUnprocessableEntity, "invalid_request", "Some of the fields are not valid.",
			map[string]string{"email": "cannot be used for a portal account"})
	}
	if err != nil {
		return staffError(c, err)
	}
	extra := map[string]any{"user_id": res.UserID.String(), "permissions": portalStrings(perms)}
	withAcknowledged(extra, acked)
	sc.owe(rec.ID, "portal_person_added", extra)
	h.flush(c, sc)
	// Only the mail: the staff view also shows the guest now on the VMID, which GET shows only to a
	// caller who may view its kind.
	return c.JSON(fiber.Map{"mail": string(res.Mail)})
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
	if err := requireMachineView(c, sc.clusterID, rec); err != nil {
		return err
	}
	target, err := h.q.GetUserByID(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return staffError(c, errStaffNoPerson)
	}
	if err != nil {
		return staffError(c, err)
	}
	req := portal.InviteRequest{InviterID: sc.caller, InviterIsStaff: true, MachineID: rec.ID, Email: target.Email, Role: portal.RoleOwner, InviteeID: userID}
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

// SendPasswordReset handles POST …/portal/users/:user_id/password-reset: a password-reset link for the
// owner or a person of the machine, issued in the transaction of `change` and mailed once it has
// committed. Only a customer account gets one (portal.IssueReset): an account that holds a role or
// signs in through a directory or single sign-on is refused, so nobody takes over a staff account
// through the portal.
func (h *PortalStaffHandler) SendPasswordReset(c fiber.Ctx, p *apischema.Params) error {
	userID, err := parseParamUUID(p.String("user_id"))
	if err != nil {
		return err
	}
	pre := func(c fiber.Ctx, _ *staffCall, rec *db.PortalMachine) error {
		if rec == nil {
			return nil // the transaction answers: nothing is handed over
		}
		if h.mailer == nil {
			return portal.ErrInvitesNotSetUp
		}
		settings, err := portal.LoadSettings(c.Context(), h.q)
		if err != nil {
			return err
		}
		ready, err := portal.CheckReady(c.Context(), h.q, settings)
		if err != nil {
			return err
		}
		if !ready.Invites() {
			return portal.ErrInvitesNotSetUp
		}
		return nil
	}
	var link portal.ResetLink
	return h.changeThen(c, p, pre, func(ctx context.Context, tx portalStaffTx, sc *staffCall, rec db.PortalMachine) error {
		if !rec.OwnerID.Valid || uuid.UUID(rec.OwnerID.Bytes) != userID {
			members, err := tx.ListPortalMachineMembersForStaff(ctx, rec.ID)
			if err != nil {
				return fmt.Errorf("read people: %w", err)
			}
			if !containsMember(members, userID) {
				return errStaffNoPerson
			}
		}
		var err error
		if link, err = portal.IssueReset(ctx, tx, userID, pgtype.UUID{Bytes: sc.caller, Valid: true}, time.Now()); err != nil {
			return err
		}
		sc.owe(rec.ID, "portal_password_reset_sent", map[string]any{"user_id": userID.String()})
		return nil
	}, func() error {
		return c.JSON(fiber.Map{"mail": string(portal.MailReset(c.Context(), h.q, h.mailer, link))})
	})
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
	// GuestID is the guest's page; null when no guest of the record's kind is on the VMID.
	GuestID     *uuid.UUID `json:"guest_id"`
	GuestName   string     `json:"guest_name"`
	Kind        string     `json:"kind"`
	OwnerEmail  string     `json:"owner_email"`
	OwnerStatus string     `json:"owner_status"`
	PeopleCount int64      `json:"people_count"`
	State       string     `json:"state"`
	Suspended   bool       `json:"suspended"`
	// RestoreAttentionAt is when a restore left the machine needing staff; null when none does.
	RestoreAttentionAt *string `json:"restore_attention_at"`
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
		return InternalError(err, "Failed to list the portal's machines")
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
			g = &portal.Guest{UID: r.GuestUid.String, CreatedAt: r.GuestCreatedAt.Time, Type: r.GuestRowType.String, Lock: r.GuestLock}
		}
		name := portalMachineName(r.GuestType, r.GuestRowType, r.GuestName, r.DisplayName)
		// As with the name: view was checked on the record's kind, so a guest of the other is not named.
		var guestID *uuid.UUID
		if r.GuestID.Valid && r.GuestRowType.String == r.GuestType {
			id := uuid.UUID(r.GuestID.Bytes)
			guestID = &id
		}
		kind := "vm"
		if r.GuestType == "lxc" {
			kind = "container"
		}
		var attentionAt *string
		if r.RestoreAttentionAt.Valid {
			s := r.RestoreAttentionAt.Time.UTC().Format(time.RFC3339)
			attentionAt = &s
		}
		items = append(items, staffMachineRowJSON{
			RestoreAttentionAt: attentionAt,
			ID:                 r.ID, ClusterID: r.ClusterID, ClusterName: r.ClusterName, Vmid: r.Vmid, GuestID: guestID, GuestName: name, Kind: kind,
			OwnerEmail: r.OwnerEmail, OwnerStatus: accountStatus(r.OwnerPending), PeopleCount: r.PeopleCount,
			State: staffMachineState(identityOf(db.PortalMachine{PveUid: r.PveUid, GuestFirstSeen: r.GuestFirstSeen, GuestType: r.GuestType,
				ReviewNeededAt: r.ReviewNeededAt, RestoreAttentionAt: r.RestoreAttentionAt},
				[]db.ListRecentPortalRestoresRow{{State: r.RestoreState, Outcome: r.RestoreOutcome}}), g),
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
