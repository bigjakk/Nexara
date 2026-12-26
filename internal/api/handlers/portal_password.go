package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/audit"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/portal"
	"github.com/bigjakk/nexara/internal/proxmox"
)

const (
	// portalPasswordPing bounds the guest agent ping that decides the method.
	portalPasswordPing = 5 * time.Second
	// portalPasswordResets is how many resets a machine takes in portalPasswordWindow.
	portalPasswordResets = 5
	portalPasswordWindow = time.Hour

	portalMethodAgent = "agent"
	portalMethodNone  = "none"
)

// portalGuestOS is the OS family a reset form adapts to (Administrator on Windows): from the
// OS the guest agent last reported, else the VM's Proxmox ostype. An agent's id other than
// mswindows is a Linux distribution's (ubuntu, debian, ...), except the BSDs.
func portalGuestOS(g db.Vm) string {
	v := strings.ToLower(strings.TrimSpace(g.Ostype))
	if v == "" {
		v = strings.ToLower(strings.TrimSpace(g.ConfigOstype))
	}
	switch {
	case v == "mswindows" || strings.HasPrefix(v, "win") || strings.HasPrefix(v, "w2k") || v == "wxp" || v == "wvista":
		return "windows"
	case v == "" || v == "other" || v == "solaris" || v == "illumos" || v == "macos" || v == "darwin" ||
		v == "freebsd" || v == "openbsd" || v == "netbsd" || v == "dragonfly":
		return "other"
	}
	return "linux" // l24, l26, or a Linux distribution's id from the agent
}

// portalNoneReason says why no reset is possible: the machine is not running, or its guest
// agent did not answer (not installed, not started, or the VM's agent option is off).
func portalNoneReason(g db.Vm) string {
	if g.Status != "running" {
		return "not_running"
	}
	return "no_agent"
}

// portalAgentRefused reports whether the guest itself turned the reset down: an unknown user, a
// password its rules reject, or a failure inside the guest. Proxmox prefixes "Agent error:" only
// once the agent has answered (check_agent_error; a Windows guest: "failed to set password: The
// user name could not be found."); an agent that is off, absent or silent fails without it. A
// refusal inside a 200 (AgentRefusedError) is what other agent commands send.
func portalAgentRefused(err error) bool {
	var apiErr *proxmox.APIError
	return proxmox.IsAgentRefused(err) || errors.As(err, &apiErr) && strings.Contains(apiErr.Message, "Agent error:")
}

// There is no cloud-init fallback on purpose: qemu-server writes cipassword into the guest's
// user-data unquoted (a crafted value can inject cloud-config), the setting outlives the
// person's access, and a Windows guest keeps it in plain text.
var portalUsernameRE = regexp.MustCompile(`^[a-zA-Z0-9._][a-zA-Z0-9._-]{0,31}$`)

// PortalPasswordBackend is the Proxmox and audit side of the password routes. Nothing it
// returns reaches a portal user, and none of its errors may be echoed to one.
type PortalPasswordBackend interface {
	// Method says what a reset would use now: the agent when a running VM's agent answers a
	// ping within the budget, none when it is not running or not configured. Any other
	// ping failure (a timeout, a 5xx) is an error: it is not "no agent".
	Method(c fiber.Ctx, guest db.Vm) (string, error)
	// SetViaAgent sets the guest user's password through the guest agent (not crypted).
	SetViaAgent(c fiber.Ctx, guest db.Vm, username, password string) error
	// Reserve takes one of the machine's resets: under a lock held across every replica it
	// counts the attempts since the given time, and when fewer than limit it files an attempt
	// row and says true. It runs before Proxmox is asked.
	Reserve(c fiber.Ctx, guest db.Vm, machineID uuid.UUID, since time.Time, limit int64) (bool, error)
	// Audit files one result row. details never holds the password.
	Audit(c fiber.Ctx, guest db.Vm, machineID uuid.UUID, action string, details json.RawMessage)
}

type portalPasswordBackend struct {
	pool          *pgxpool.Pool
	queries       *db.Queries
	encryptionKey string
	eventPub      *events.Publisher
}

func (b *portalPasswordBackend) resolve(c fiber.Ctx, guest db.Vm) (string, *proxmox.Client, error) {
	node, err := b.queries.GetNode(c.Context(), guest.NodeID)
	if err != nil {
		return "", nil, err
	}
	px, err := CreateProxmoxClient(c, b.queries, b.encryptionKey, guest.ClusterID)
	return node.Name, px, err
}

// portalAgentPinger is the one Proxmox read the method decision makes.
type portalAgentPinger interface {
	GuestAgentRead(ctx context.Context, node string, vmid int, command string) (json.RawMessage, error)
}

// portalPasswordMethod decides from the guest's state and one agent ping: agent when a running
// VM's agent answers, none when it is not running or has no agent. Any other ping failure (a
// timeout, a node error) is an error: it must never read as "no agent".
func portalPasswordMethod(ctx context.Context, px portalAgentPinger, node string, guest db.Vm) (string, error) {
	if guest.Status != "running" {
		return portalMethodNone, nil
	}
	ctx, cancel := context.WithTimeout(ctx, portalPasswordPing)
	defer cancel()
	res, err := px.GuestAgentRead(ctx, node, int(guest.Vmid), "ping")
	switch {
	case err != nil:
		return "", err
	case res == nil: // GuestAgentRead's "no agent answers": not running or not configured
		return portalMethodNone, nil
	}
	return portalMethodAgent, nil
}

func (b *portalPasswordBackend) Method(c fiber.Ctx, guest db.Vm) (string, error) {
	if guest.Status != "running" {
		return portalMethodNone, nil
	}
	node, px, err := b.resolve(c, guest)
	if err != nil {
		return "", err
	}
	return portalPasswordMethod(c.Context(), px, node, guest)
}

func (b *portalPasswordBackend) SetViaAgent(c fiber.Ctx, guest db.Vm, username, password string) error {
	node, px, err := b.resolve(c, guest)
	if err != nil {
		return err
	}
	return px.GuestAgentSetUserPassword(c.Context(), node, int(guest.Vmid), username, password, false)
}

// portalResetTx is the one short transaction a reservation runs in; nothing else is asked of
// the pool while it is open.
type portalResetTx interface {
	Lock(ctx context.Context, machineID uuid.UUID) error
	Count(ctx context.Context, machineID uuid.UUID, since time.Time) (int64, error)
	// Insert files the attempt row on the transaction; announce publishes it once committed.
	Insert(ctx context.Context, p db.InsertAuditLogParams) (announce func(), err error)
	Commit(ctx context.Context) error
	Rollback(ctx context.Context) error
}

type portalResetStore interface {
	Begin(ctx context.Context) (portalResetTx, error)
}

// reservePortalReset takes one of the machine's resets: lock, count, file the attempt and
// commit, in one transaction, and only then returns. Any failure fails closed with no attempt.
func reservePortalReset(ctx context.Context, store portalResetStore, machineID uuid.UUID, since time.Time, limit int64, attempt db.InsertAuditLogParams) (bool, error) {
	tx, err := store.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }() // a no-op once committed
	if err := tx.Lock(ctx, machineID); err != nil {
		return false, err
	}
	n, err := tx.Count(ctx, machineID, since)
	if err != nil || n >= limit {
		return false, err
	}
	announce, err := tx.Insert(ctx, attempt)
	if err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	announce()
	return true, nil
}

type pgResetStore struct {
	pool     *pgxpool.Pool
	queries  *db.Queries
	eventPub *events.Publisher
}

type pgResetTx struct {
	tx       pgx.Tx
	q        *db.Queries
	eventPub *events.Publisher
}

func (s pgResetStore) Begin(ctx context.Context) (portalResetTx, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	return pgResetTx{tx: tx, q: s.queries.WithTx(tx), eventPub: s.eventPub}, nil
}

func (t pgResetTx) Lock(ctx context.Context, id uuid.UUID) error {
	return t.q.LockPortalPasswordResets(ctx, id)
}

func (t pgResetTx) Count(ctx context.Context, id uuid.UUID, since time.Time) (int64, error) {
	return t.q.CountPortalPasswordResets(ctx, db.CountPortalPasswordResetsParams{MachineID: id, Since: since})
}

func (t pgResetTx) Insert(ctx context.Context, p db.InsertAuditLogParams) (func(), error) {
	return audit.WriteDeferred(ctx, t.q, t.eventPub, p)
}
func (t pgResetTx) Commit(ctx context.Context) error   { return t.tx.Commit(ctx) }
func (t pgResetTx) Rollback(ctx context.Context) error { return t.tx.Rollback(ctx) }

func (b *portalPasswordBackend) Reserve(c fiber.Ctx, guest db.Vm, machineID uuid.UUID, since time.Time, limit int64) (bool, error) {
	uid, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return false, errors.New("no account in the request")
	}
	details, _ := json.Marshal(map[string]any{"vmid": guest.Vmid, "via": "portal"})
	return reservePortalReset(c.Context(), pgResetStore{pool: b.pool, queries: b.queries, eventPub: b.eventPub}, machineID, since, limit,
		db.InsertAuditLogParams{
			ClusterID: ClusterUUID(guest.ClusterID), UserID: UserUUID(uid), ResourceType: "portal_machine",
			ResourceID: machineID.String(), Action: "portal_password_reset_attempt", Details: details,
		})
}

func (b *portalPasswordBackend) Audit(c fiber.Ctx, guest db.Vm, machineID uuid.UUID, action string, details json.RawMessage) {
	AuditLog(c, b.queries, b.eventPub, ClusterUUID(guest.ClusterID), "portal_machine", machineID.String(), action, details)
}

// PortalPasswordHandler serves a VM's password reset. The password reaches Proxmox and
// nothing else: not a log, an audit row, an event or an answer.
type PortalPasswordHandler struct {
	backend PortalPasswordBackend
	now     func() time.Time
}

// NewPortalPasswordHandler creates the portal password handler over the database and Proxmox.
func NewPortalPasswordHandler(pool *pgxpool.Pool, queries *db.Queries, encryptionKey string, eventPub *events.Publisher) *PortalPasswordHandler {
	return &PortalPasswordHandler{backend: &portalPasswordBackend{pool: pool, queries: queries, encryptionKey: encryptionKey, eventPub: eventPub}}
}

func (h *PortalPasswordHandler) clock() time.Time {
	if h.now != nil {
		return h.now()
	}
	return time.Now()
}

// portalPasswordGuest is the confirmed VM a reset is for; a container or a template is refused.
func portalPasswordGuest(c fiber.Ctx) (portal.Access, db.Vm, error) {
	a, guest, err := portalGuestFor(c, portal.SettingsPassword)
	if err != nil {
		return a, guest, err
	}
	if guest.Type == "lxc" || guest.Template {
		return a, guest, portalConflict("not_supported", "Passwords can't be reset here for this machine")
	}
	return a, guest, nil
}

// Method handles GET /api/v1/portal/machines/:machine_id/password.
func (h *PortalPasswordHandler) Method(c fiber.Ctx, _ *apischema.Params) error {
	a, guest, err := portalPasswordGuest(c)
	if err != nil {
		return err
	}
	method, err := h.backend.Method(c, guest)
	if err != nil {
		slog.Warn("portal password reset: reading the method failed", "machine_id", a.MachineID, "error", err)
		return portalUnavailable()
	}
	answer := fiber.Map{"method": method, "os": portalGuestOS(guest)}
	if method == portalMethodNone {
		answer["reason"] = portalNoneReason(guest)
	}
	return c.JSON(answer)
}

func portalUnavailable() error {
	return slugError{err: fiber.NewError(fiber.StatusServiceUnavailable, "Could not check the machine: try again in a minute"), slug: "unavailable"}
}

func portalUnprocessable(slug, message string) error {
	return slugError{err: fiber.NewError(fiber.StatusUnprocessableEntity, message), slug: slug}
}

// validPortalPassword is 5 to 1024 characters (Proxmox's bounds), none of them a control character.
func validPortalPassword(pw string) bool {
	n := utf8.RuneCountInString(pw)
	if n < 5 || n > 1024 || !utf8.ValidString(pw) {
		return false
	}
	return !strings.ContainsFunc(pw, portalControl)
}

// portalControl is a control character, the line and paragraph separators (U+2028, U+2029) included.
func portalControl(r rune) bool { return unicode.IsControl(r) || r == '\u2028' || r == '\u2029' }

// redactPassword is text with every copy of the password gone: the one thing a log line about
// a failed reset may say of an error.
func redactPassword(text, password string) string {
	return strings.ReplaceAll(text, password, "[redacted]")
}

// Reset handles POST /api/v1/portal/machines/:machine_id/password.
func (h *PortalPasswordHandler) Reset(c fiber.Ctx, p *apischema.Params) error {
	a, guest, err := portalPasswordGuest(c)
	if err != nil {
		return err
	}
	if a.RestoreOpen() {
		return portalRestoreRunning()
	}
	username, password := p.String("username"), p.String("password")
	if !portalUsernameRE.MatchString(username) {
		return portalUnprocessable("invalid_username", "The username must be 1 to 32 letters, digits, dots, dashes or underscores")
	}
	if !validPortalPassword(password) {
		return portalUnprocessable("invalid_password", "The password must be 5 to 1024 characters, with no control characters")
	}
	method, err := h.backend.Method(c, guest)
	if err != nil {
		slog.Warn("portal password reset: reading the method failed", "machine_id", a.MachineID, "error", err)
		return portalUnavailable()
	}
	if method != portalMethodAgent {
		if portalNoneReason(guest) == "not_running" {
			return portalConflict("not_running", "Start the machine to reset a password")
		}
		return portalConflict("agent_unavailable", "Install the QEMU guest agent to reset passwords here")
	}
	ok, err := h.backend.Reserve(c, guest, a.MachineID, h.clock().Add(-portalPasswordWindow), portalPasswordResets)
	if err != nil {
		slog.Error("portal password reset: counting the resets failed", "machine_id", a.MachineID, "error", err)
		return fiber.NewError(fiber.StatusServiceUnavailable, "Portal check failed")
	}
	if !ok {
		return slugError{err: fiber.NewError(fiber.StatusTooManyRequests, "Too many password resets: try again later"), slug: "too_many_resets"}
	}
	err = h.backend.SetViaAgent(c, guest, username, password)
	details := map[string]any{"username": username, "method": method, "vmid": guest.Vmid, "via": "portal"}
	if err != nil {
		slog.Warn("portal password reset: the reset failed", "machine_id", a.MachineID, "error", redactPassword(err.Error(), password))
		details["outcome"] = "failed"
		raw, _ := json.Marshal(details)
		h.backend.Audit(c, guest, a.MachineID, "portal_password_reset_failed", raw)
		if portalAgentRefused(err) {
			return portalUnprocessable("password_refused", "The machine refused the change. Check the user name and that the password meets its rules; if both are right, ask your provider")
		}
		return slugError{err: fiber.NewError(fiber.StatusBadGateway, "The password could not be changed: try again in a minute"), slug: "password_failed"}
	}
	raw, _ := json.Marshal(details)
	h.backend.Audit(c, guest, a.MachineID, "portal_password_reset", raw)
	return c.JSON(fiber.Map{"method": method})
}
