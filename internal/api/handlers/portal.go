package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/portal"
)

// PortalDirectory is the PortalLoader plus the one listing the portal's machine
// list starts from.
type PortalDirectory interface {
	PortalLoader
	ListMachines(ctx context.Context, userID uuid.UUID) ([]db.ListPortalMachinesForUserRow, error)
	CountMachines(ctx context.Context, userID uuid.UUID) (int64, error)
	// MarkOpened records a member's first open of a machine; later calls change nothing.
	MarkOpened(ctx context.Context, machineID, userID uuid.UUID) error
}

// portalStore is the part of *db.Queries the portal's reads use.
type portalStore interface {
	portal.Querier
	portal.SettingsQuerier
	ListPortalMachinesForUser(ctx context.Context, userID uuid.UUID) ([]db.ListPortalMachinesForUserRow, error)
	CountPortalMachinesForUser(ctx context.Context, userID uuid.UUID) (int64, error)
	MarkPortalMemberOpened(ctx context.Context, arg db.MarkPortalMemberOpenedParams) (int64, error)
}

type portalDirectory struct {
	q        portalStore
	queries  *db.Queries
	eventPub *events.Publisher
}

// NewPortalDirectory backs the portal gate and handlers with the database.
func NewPortalDirectory(queries *db.Queries, eventPub *events.Publisher) PortalDirectory {
	return &portalDirectory{q: queries, queries: queries, eventPub: eventPub}
}

func (d *portalDirectory) Enabled(ctx context.Context) (bool, error) { return portal.Enabled(ctx, d.q) }

func (d *portalDirectory) Load(ctx context.Context, userID, machineID uuid.UUID) (portal.Access, error) {
	return portal.Load(ctx, d.q, userID, machineID)
}

func (d *portalDirectory) ListMachines(ctx context.Context, userID uuid.UUID) ([]db.ListPortalMachinesForUserRow, error) {
	return d.q.ListPortalMachinesForUser(ctx, userID)
}

func (d *portalDirectory) CountMachines(ctx context.Context, userID uuid.UUID) (int64, error) {
	return d.q.CountPortalMachinesForUser(ctx, userID)
}

func (d *portalDirectory) MarkOpened(ctx context.Context, machineID, userID uuid.UUID) error {
	_, err := d.q.MarkPortalMemberOpened(ctx, db.MarkPortalMemberOpenedParams{MachineID: machineID, UserID: userID})
	return err
}

// AuditDetached records that this request ended a record because its VMID now
// names a different guest. The request that made the change writes the row, once.
// portalDetachDetails is the audit row's details: what changed, which rule fired and who asked.
func portalDetachDetails(requestedBy uuid.UUID, e *portal.DetachedError) map[string]any {
	return map[string]any{
		"vmid": e.Vmid, "reason": "guest_changed", "rule": e.Rule,
		"old_uid": e.OldUID, "new_uid": e.NewUID, "old_type": e.OldType, "new_type": e.NewType,
		"requested_by": requestedBy.String(), "via": "portal",
	}
}

// The actor is the system: the caller did nothing but ask. The row carries the
// cluster, so a cluster-scoped auditor sees it, and who asked. A failed insert is
// logged at error level by the shared audit path; the detach has already committed.
func (d *portalDirectory) AuditDetached(c fiber.Ctx, requestedBy uuid.UUID, e *portal.DetachedError) {
	details, err := json.Marshal(portalDetachDetails(requestedBy, e))
	if err != nil {
		slog.Error("portal detach audit: encoding the details failed", "machine_id", e.MachineID, "error", err)
		return
	}
	AuditLogAs(c, d.queries, d.eventPub, uuid.Nil, ClusterUUID(e.ClusterID), "portal_machine", e.MachineID.String(),
		"portal_machine_detached", details)
}

// PortalHandler serves the self-service portal's own routes. Its responses are
// allowlists: a field a portal user must not see (node, cluster, VMID, storage,
// pool, tags, HA, a UPID) has no place in these structs.
type PortalHandler struct {
	dir PortalDirectory
}

// NewPortalHandler creates the portal handler.
func NewPortalHandler(dir PortalDirectory) *PortalHandler { return &PortalHandler{dir: dir} }

type portalMeResponse struct {
	Enabled      bool `json:"enabled"`
	Staff        bool `json:"staff"`
	MachineCount int  `json:"machine_count"`
}

type portalMachineItem struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Kind        string    `json:"kind"`
	State       string    `json:"state"`
	Available   bool      `json:"available"`
	IsOwner     bool      `json:"is_owner"`
	Permissions []string  `json:"permissions"`
}

type portalMachineDetail struct {
	portalMachineItem
	Suspended       bool `json:"suspended"`
	SnapshotLimit   int  `json:"snapshot_limit"`
	MemorySnapshots bool `json:"memory_snapshots"`

	// Only while the machine is available.
	CPUCount      *int32  `json:"cpu_count,omitempty"`
	MemoryBytes   *int64  `json:"memory_bytes,omitempty"`
	DiskBytes     *int64  `json:"disk_bytes,omitempty"`
	UptimeSeconds *int64  `json:"uptime_seconds,omitempty"`
	OS            *string `json:"os,omitempty"`
}

func portalItem(a portal.Access) portalMachineItem {
	item := portalMachineItem{
		ID:          a.MachineID,
		Name:        a.DisplayName, // the stored name, until the guest is confirmed and answers with its own
		Kind:        "vm",
		State:       "unavailable",
		IsOwner:     a.IsOwner,
		Permissions: []string{},
	}
	if a.GuestType == "lxc" {
		item.Kind = "container"
	}
	if a.State == portal.ReviewNeeded {
		item.State = "review"
	}
	for _, p := range a.Effective() {
		item.Permissions = append(item.Permissions, string(p))
	}
	if g, err := a.Guest(); err == nil {
		item.Name, item.State, item.Available = portal.GuestDisplayName(g.Name), g.Status, true
	}
	return item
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
	rows, err := h.dir.ListMachines(c.Context(), userID)
	if err != nil {
		slog.Error("portal machines: listing failed", "error", err)
		return fiber.NewError(fiber.StatusServiceUnavailable, "Portal check failed")
	}
	items := make([]portalMachineItem, 0, len(rows))
	for _, row := range rows {
		a, err := h.dir.Load(c.Context(), userID, row.ID)
		if err != nil {
			if errors.Is(err, portal.ErrNoAccess) {
				auditPortalDetach(c, h.dir, userID, err)
				continue
			}
			slog.Error("portal machines: the access check failed", "machine_id", row.ID, "error", err)
			return fiber.NewError(fiber.StatusServiceUnavailable, "Portal check failed")
		}
		items = append(items, portalItem(a))
	}
	return RespondItems(c, items)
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
	detail := portalMachineDetail{
		portalMachineItem: portalItem(a),
		Suspended:         a.Suspended,
		SnapshotLimit:     a.SnapshotLimit,
		MemorySnapshots:   a.MemorySnapshots,
	}
	if g, err := a.Guest(); err == nil {
		os := g.Ostype
		if os == "" {
			os = g.ConfigOstype
		}
		detail.CPUCount, detail.MemoryBytes, detail.DiskBytes = &g.CpuCount, &g.MemTotal, &g.DiskTotal
		detail.UptimeSeconds, detail.OS = &g.Uptime, &os
	}
	return c.JSON(detail)
}
