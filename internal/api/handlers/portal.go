package handlers

import (
	"context"
	"log/slog"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/portal"
)

// PortalDirectory is the PortalLoader plus the reads the portal's answers make
// (portal.Directory) and the two the routes add.
type PortalDirectory interface {
	PortalLoader
	portal.Directory
	CountMachines(ctx context.Context, userID uuid.UUID) (int64, error)
	// MarkOpened records a member's first open of a machine; later calls change nothing.
	MarkOpened(ctx context.Context, machineID, userID uuid.UUID) error
}

// portalStore is the part of *db.Queries the portal's reads use.
type portalStore interface {
	portal.DBQuerier
	CountPortalMachinesForUser(ctx context.Context, userID uuid.UUID) (int64, error)
	MarkPortalMemberOpened(ctx context.Context, arg db.MarkPortalMemberOpenedParams) (int64, error)
}

type portalDirectory struct {
	portal.DB
	q        portalStore
	queries  *db.Queries
	eventPub *events.Publisher
}

// NewPortalDirectory backs the portal gate and handlers with the database.
func NewPortalDirectory(queries *db.Queries, eventPub *events.Publisher) PortalDirectory {
	return &portalDirectory{DB: portal.DB{Q: queries}, q: queries, queries: queries, eventPub: eventPub}
}

func (d *portalDirectory) CountMachines(ctx context.Context, userID uuid.UUID) (int64, error) {
	return d.q.CountPortalMachinesForUser(ctx, userID)
}

func (d *portalDirectory) MarkOpened(ctx context.Context, machineID, userID uuid.UUID) error {
	_, err := d.q.MarkPortalMemberOpened(ctx, db.MarkPortalMemberOpenedParams{MachineID: machineID, UserID: userID})
	return err
}

// AuditDetached records that this request ended a record because its VMID now
// names a different guest. The request that made the change writes the row, once;
// the portal socket's feeder writes the same row for a detach its read made. The
// actor is the system: the caller did nothing but ask. A failed insert is logged at
// error level by the shared audit path; the detach has already committed.
func (d *portalDirectory) AuditDetached(c fiber.Ctx, requestedBy uuid.UUID, e *portal.DetachedError) {
	details, err := portal.DetachAuditDetails(requestedBy, e)
	if err != nil {
		slog.Error("portal detach audit: encoding the details failed", "machine_id", e.MachineID, "error", err)
		return
	}
	AuditLogAs(c, d.queries, d.eventPub, uuid.Nil, ClusterUUID(e.ClusterID), portal.AuditResourceMachine, e.MachineID.String(),
		portal.AuditActionDetached, details)
}

// PortalHandler serves the self-service portal's own routes. Its answers are
// internal/portal's allowlists (view.go), which the portal socket sends too.
type PortalHandler struct {
	dir PortalDirectory
	now func() time.Time
}

// NewPortalHandler creates the portal handler.
func NewPortalHandler(dir PortalDirectory) *PortalHandler {
	return &PortalHandler{dir: dir, now: time.Now}
}

type portalMeResponse struct {
	Enabled      bool `json:"enabled"`
	Staff        bool `json:"staff"`
	MachineCount int  `json:"machine_count"`
}

// Me answers the caller's own portal status. It answers while the portal is off,
// so the SPA can tell "off" from "not a member".
func (h *PortalHandler) Me(c fiber.Ctx, _ *apischema.Params) error {
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return fiber.NewError(fiber.StatusUnauthorized, "Authentication required")
	}
	if err := portalSessionOnly(c); err != nil {
		return err
	}
	on, err := h.dir.Enabled(c.Context())
	if err != nil {
		slog.Error("portal me: reading the portal switch failed", "error", err)
		return fiber.NewError(fiber.StatusServiceUnavailable, "Portal check failed")
	}
	staff, err := callerHoldsAnyPermission(c)
	if err != nil {
		return err
	}
	resp := portalMeResponse{Enabled: on, Staff: staff}
	if on {
		// A count, not a per-machine Load: this is a badge, and a machine the list
		// later drops as detached is rare and harmless.
		n, err := h.dir.CountMachines(c.Context(), userID)
		if err != nil {
			slog.Error("portal me: counting machines failed", "error", err)
			return fiber.NewError(fiber.StatusServiceUnavailable, "Portal check failed")
		}
		resp.MachineCount = int(n)
	}
	return c.JSON(resp)
}

// ListMachines lists the machines the caller owns or was added to. Identity is
// decided per machine (portal.Load), so a record whose guest changed is skipped.
func (h *PortalHandler) ListMachines(c fiber.Ctx, _ *apischema.Params) error {
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return fiber.NewError(fiber.StatusUnauthorized, "Authentication required")
	}
	if err := portalSessionOnly(c); err != nil {
		return err
	}
	on, err := h.dir.Enabled(c.Context())
	if err != nil {
		slog.Error("portal machines: reading the portal switch failed", "error", err)
		return fiber.NewError(fiber.StatusServiceUnavailable, "Portal check failed")
	}
	if !on {
		return portalNotFound()
	}
	list, err := portal.List(c.Context(), h.dir, userID, h.now())
	for _, d := range list.Detached {
		h.dir.AuditDetached(c, userID, d)
	}
	if err != nil {
		slog.Error("portal machines: listing failed", "error", err)
		return fiber.NewError(fiber.StatusServiceUnavailable, "Portal check failed")
	}
	return RespondItems(c, list.Items)
}

// GetMachine answers one machine. RequirePortalPermission has already decided
// the caller may read it and left the access in Locals.
func (h *PortalHandler) GetMachine(c fiber.Ctx, _ *apischema.Params) error {
	a, ok := c.Locals(LocalsPortalAccess).(portal.Access)
	if !ok {
		slog.Error("portal machine: the gate left no access in the request")
		return fiber.NewError(fiber.StatusInternalServerError, "Portal access not resolved")
	}
	// A member's first open of the machine is recorded once; a failure only costs the stamp.
	if userID, ok := c.Locals("user_id").(uuid.UUID); ok && !a.IsOwner {
		if err := h.dir.MarkOpened(c.Context(), a.MachineID, userID); err != nil {
			slog.Warn("portal machine: recording the first open failed", "machine_id", a.MachineID, "error", err)
		}
	}
	return c.JSON(portal.Detail(c.Context(), h.dir, a, h.now()))
}
