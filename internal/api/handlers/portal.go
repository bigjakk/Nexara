package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"time"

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
	// LatestSamples is the newest metric samples of each named guest row (vms.id), newest
	// first within a guest, at or after since and at or after the guest's own not-before.
	LatestSamples(ctx context.Context, guests []portal.GuestWindow, since time.Time) ([]db.ListPortalVMLatestSamplesRow, error)
	// History is one guest's CPU and memory in 30 second averages, newest first, at most 120,
	// at or after since and notBefore.
	History(ctx context.Context, vmID uuid.UUID, since, notBefore time.Time) ([]db.GetPortalVMHistoryRow, error)
}

// portalStore is the part of *db.Queries the portal's reads use.
type portalStore interface {
	portal.Querier
	portal.SettingsQuerier
	ListPortalMachinesForUser(ctx context.Context, userID uuid.UUID) ([]db.ListPortalMachinesForUserRow, error)
	CountPortalMachinesForUser(ctx context.Context, userID uuid.UUID) (int64, error)
	MarkPortalMemberOpened(ctx context.Context, arg db.MarkPortalMemberOpenedParams) (int64, error)
	ListPortalVMLatestSamples(ctx context.Context, arg db.ListPortalVMLatestSamplesParams) ([]db.ListPortalVMLatestSamplesRow, error)
	GetPortalVMHistory(ctx context.Context, arg db.GetPortalVMHistoryParams) ([]db.GetPortalVMHistoryRow, error)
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

func (d *portalDirectory) LatestSamples(ctx context.Context, guests []portal.GuestWindow, since time.Time) ([]db.ListPortalVMLatestSamplesRow, error) {
	ids, notBefore := make([]uuid.UUID, len(guests)), make([]time.Time, len(guests))
	for i, g := range guests {
		ids[i], notBefore[i] = g.VMID, g.NotBefore
	}
	return d.q.ListPortalVMLatestSamples(ctx, db.ListPortalVMLatestSamplesParams{VmIds: ids, Since: since, NotBefore: notBefore})
}

func (d *portalDirectory) History(ctx context.Context, vmID uuid.UUID, since, notBefore time.Time) ([]db.GetPortalVMHistoryRow, error) {
	return d.q.GetPortalVMHistory(ctx, db.GetPortalVMHistoryParams{VmID: vmID, Since: since, NotBefore: notBefore})
}

// AuditDetached records that this request ended a record because its VMID now
// names a different guest. The request that made the change writes the row, once.
// portalDetachDetails is the audit row's details: what changed, which rule fired and who asked.
func portalDetachDetails(requestedBy uuid.UUID, e *portal.DetachedError) map[string]any {
	return e.AuditDetails(requestedBy)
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
	now func() time.Time
}

// NewPortalHandler creates the portal handler.
func NewPortalHandler(dir PortalDirectory) *PortalHandler {
	return &PortalHandler{dir: dir, now: time.Now}
}

const (
	// portalUsageFreshness is how old the newest sample may be and still be "now".
	portalUsageFreshness = 5 * time.Minute
	// portalHistoryWindow is the span the detail's history covers.
	portalHistoryWindow = time.Hour
)

// portalUsage is a guest's latest reading. The disk and network figures are
// rates between the two newest samples, whose columns are counters.
type portalUsage struct {
	CPU          float64 `json:"cpu"`
	MemoryUsed   int64   `json:"memory_used"`
	MemoryTotal  int64   `json:"memory_total"`
	DiskReadBps  int64   `json:"disk_read_bps"`
	DiskWriteBps int64   `json:"disk_write_bps"`
	NetInBps     int64   `json:"net_in_bps"`
	NetOutBps    int64   `json:"net_out_bps"`
}

type portalHistoryPoint struct {
	T          time.Time `json:"t"`
	CPU        float64   `json:"cpu"`
	MemoryUsed int64     `json:"memory_used"`
}

// usageFromSamples turns one guest's samples (newest first) into its usage, or nil
// when it has none or the newest is older than the freshness window. The network
// rates come from the two newest samples; each disk rate from the two newest whose
// counter was really read: a sample flagged disk_unreported carries a counter
// forward, and a zero on a guest showing CPU or memory is a counter PVE never
// reported (the alert engine and the metric series read them the same way).
func usageFromSamples(rows []db.ListPortalVMLatestSamplesRow, now time.Time) *portalUsage {
	if len(rows) == 0 || now.Sub(rows[0].SampleTime) > portalUsageFreshness {
		return nil
	}
	latest := rows[0]
	u := &portalUsage{CPU: latest.CpuUsage, MemoryUsed: latest.MemUsed, MemoryTotal: latest.MemTotal}
	rate := func(a, b db.ListPortalVMLatestSamplesRow, counter func(db.ListPortalVMLatestSamplesRow) int64) int64 {
		secs := a.SampleTime.Sub(b.SampleTime).Seconds()
		if secs <= 0 {
			return 0
		}
		return int64(math.Round(math.Max(0, float64(counter(a)-counter(b))/secs)))
	}
	if len(rows) >= 2 {
		u.NetInBps = rate(latest, rows[1], func(r db.ListPortalVMLatestSamplesRow) int64 { return r.NetIn })
		u.NetOutBps = rate(latest, rows[1], func(r db.ListPortalVMLatestSamplesRow) int64 { return r.NetOut })
	}
	disk := func(counter func(db.ListPortalVMLatestSamplesRow) int64) int64 {
		var read []db.ListPortalVMLatestSamplesRow
		for _, r := range rows {
			if !r.DiskUnreported && (counter(r) != 0 || (r.CpuUsage == 0 && r.MemUsed == 0)) {
				read = append(read, r)
				if len(read) == 2 {
					return rate(read[0], read[1], counter)
				}
			}
		}
		return 0
	}
	u.DiskReadBps = disk(func(r db.ListPortalVMLatestSamplesRow) int64 { return r.DiskRead })
	u.DiskWriteBps = disk(func(r db.ListPortalVMLatestSamplesRow) int64 { return r.DiskWrite })
	return u
}

// usageFor reads the latest usage of each guest row. A failed read is logged and
// leaves every usage empty: it decorates the answer, it is not the answer.
func (h *PortalHandler) usageFor(c fiber.Ctx, guests []portal.GuestWindow) map[uuid.UUID]*portalUsage {
	out := map[uuid.UUID]*portalUsage{}
	if len(guests) == 0 {
		return out
	}
	now := h.now()
	rows, err := h.dir.LatestSamples(c.Context(), guests, now.Add(-portalUsageFreshness))
	if err != nil {
		slog.Warn("portal usage: reading the samples failed", "error", err)
		return out
	}
	byGuest := map[uuid.UUID][]db.ListPortalVMLatestSamplesRow{}
	for _, r := range rows {
		byGuest[r.VmID] = append(byGuest[r.VmID], r)
	}
	for id, samples := range byGuest {
		out[id] = usageFromSamples(samples, now)
	}
	return out
}

// historyFor is the last hour of a guest's CPU and memory, oldest first, at most 120
// points; empty (never nil) when there are none or the read failed.
func (h *PortalHandler) historyFor(c fiber.Ctx, g portal.GuestWindow) []portalHistoryPoint {
	points := []portalHistoryPoint{}
	rows, err := h.dir.History(c.Context(), g.VMID, h.now().Add(-portalHistoryWindow), g.NotBefore)
	if err != nil {
		slog.Warn("portal history: reading the samples failed", "error", err)
		return points
	}
	for i := len(rows) - 1; i >= 0 && len(points) < 120; i-- { // the query is newest first
		points = append(points, portalHistoryPoint{T: rows[i].BucketTime.UTC(), CPU: rows[i].Cpu, MemoryUsed: int64(math.Round(rows[i].MemUsed))})
	}
	return points
}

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
	// Suspended is staff's hold: the machine reads but takes no action.
	Suspended bool `json:"suspended"`
	// Usage is the guest's latest reading; null when it is not available or has none.
	Usage *portalUsage `json:"usage"`
}

// portalRestoreJSON is all a portal user learns of a restore: its state, when it began, the time of
// the backup it restores and how it ended ("" while it has not). Nothing of where the backup was.
type portalRestoreJSON struct {
	State      string `json:"state"`
	StartedAt  string `json:"started_at"`
	BackupTime string `json:"backup_time"`
	Outcome    string `json:"outcome"`
	// Attention is true while the machine waits for its provider: power, Check and Restore answer
	// needs_provider. False otherwise, a retryable failed restore included.
	Attention bool `json:"attention"`
}

// portalRestoreView is a machine's restore as the portal shows it: the open one, else the latest,
// else null.
func portalRestoreView(a portal.Access) *portalRestoreJSON {
	r := a.Restore
	if r == nil {
		return nil
	}
	return &portalRestoreJSON{
		State: r.State, StartedAt: r.StartedAt.UTC().Format(time.RFC3339), BackupTime: r.BackupTime.UTC().Format(time.RFC3339), Outcome: r.Outcome, Attention: a.RestoreNeedsProvider(),
	}
}

type portalMachineDetail struct {
	portalMachineItem
	SnapshotLimit   int  `json:"snapshot_limit"`
	MemorySnapshots bool `json:"memory_snapshots"`
	// Restore is the open own-backup restore, else the latest; null when the machine has had none.
	Restore *portalRestoreJSON `json:"restore"`
	// History is the last hour, oldest first; empty when the machine is not available.
	History []portalHistoryPoint `json:"history"`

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
		Suspended:   a.Suspended,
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
	var guestIDs []portal.GuestWindow
	guestOf := map[uuid.UUID]uuid.UUID{} // machine id -> its guest row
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
		if g, err := a.Guest(); err == nil {
			guestIDs = append(guestIDs, portal.GuestWindow{VMID: g.ID, NotBefore: a.HandedOverAt})
			guestOf[a.MachineID] = g.ID
		}
	}
	usage := h.usageFor(c, guestIDs)
	for i := range items {
		if id, ok := guestOf[items[i].ID]; ok {
			items[i].Usage = usage[id]
		}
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
		SnapshotLimit:     a.SnapshotLimit,
		MemorySnapshots:   a.MemorySnapshots,
		Restore:           portalRestoreView(a),
		History:           []portalHistoryPoint{},
	}
	if g, err := a.Guest(); err == nil {
		window := portal.GuestWindow{VMID: g.ID, NotBefore: a.HandedOverAt}
		detail.Usage = h.usageFor(c, []portal.GuestWindow{window})[g.ID]
		detail.History = h.historyFor(c, window)
		os := g.Ostype
		if os == "" {
			os = g.ConfigOstype
		}
		detail.CPUCount, detail.MemoryBytes, detail.DiskBytes = &g.CpuCount, &g.MemTotal, &g.DiskTotal
		detail.UptimeSeconds, detail.OS = &g.Uptime, &os
	}
	return c.JSON(detail)
}
