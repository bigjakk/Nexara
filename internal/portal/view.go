package portal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"time"

	"github.com/google/uuid"

	db "github.com/bigjakk/nexara/internal/db/generated"
)

// The portal's answers about machines, built here so the REST routes and the
// portal socket (internal/ws) send the same bytes. Each is an allowlist: a field
// a portal user must not see (node, cluster, VMID, storage, pool, tags, HA, a
// UPID) has no place in these structs.

// Readings is what a machine's answer reads besides the person's access.
type Readings interface {
	// LatestSamples is the newest metric samples of each named guest row (vms.id), newest
	// first within a guest, at or after since and at or after the guest's own not-before.
	LatestSamples(ctx context.Context, guests []GuestWindow, since time.Time) ([]db.ListPortalVMLatestSamplesRow, error)
	// History is one guest's CPU and memory in 30 second averages, newest first, at most 120,
	// at or after since and notBefore.
	History(ctx context.Context, vmID uuid.UUID, since, notBefore time.Time) ([]db.GetPortalVMHistoryRow, error)
}

// Directory is Readings plus a person's machines and their access to one.
type Directory interface {
	Readings
	ListMachines(ctx context.Context, userID uuid.UUID) ([]db.ListPortalMachinesForUserRow, error)
	Load(ctx context.Context, userID, machineID uuid.UUID) (Access, error)
}

// DBQuerier is the part of *db.Queries a DB directory reads.
type DBQuerier interface {
	Querier
	SettingsQuerier
	ListPortalMachinesForUser(ctx context.Context, userID uuid.UUID) ([]db.ListPortalMachinesForUserRow, error)
	ListPortalVMLatestSamples(ctx context.Context, arg db.ListPortalVMLatestSamplesParams) ([]db.ListPortalVMLatestSamplesRow, error)
	GetPortalVMHistory(ctx context.Context, arg db.GetPortalVMHistoryParams) ([]db.GetPortalVMHistoryRow, error)
}

// DB is a Directory over the database, with the portal switch.
type DB struct{ Q DBQuerier }

// Enabled reads the install-wide portal switch.
func (d DB) Enabled(ctx context.Context) (bool, error) { return Enabled(ctx, d.Q) }

// Load is portal.Load over the database.
func (d DB) Load(ctx context.Context, userID, machineID uuid.UUID) (Access, error) {
	return Load(ctx, d.Q, userID, machineID)
}

// ListMachines is the active records the person owns or was added to.
func (d DB) ListMachines(ctx context.Context, userID uuid.UUID) ([]db.ListPortalMachinesForUserRow, error) {
	return d.Q.ListPortalMachinesForUser(ctx, userID)
}

// LatestSamples implements Readings.
func (d DB) LatestSamples(ctx context.Context, guests []GuestWindow, since time.Time) ([]db.ListPortalVMLatestSamplesRow, error) {
	ids, notBefore := make([]uuid.UUID, len(guests)), make([]time.Time, len(guests))
	for i, g := range guests {
		ids[i], notBefore[i] = g.VMID, g.NotBefore
	}
	return d.Q.ListPortalVMLatestSamples(ctx, db.ListPortalVMLatestSamplesParams{VmIds: ids, Since: since, NotBefore: notBefore})
}

// History implements Readings.
func (d DB) History(ctx context.Context, vmID uuid.UUID, since, notBefore time.Time) ([]db.GetPortalVMHistoryRow, error) {
	return d.Q.GetPortalVMHistory(ctx, db.GetPortalVMHistoryParams{VmID: vmID, Since: since, NotBefore: notBefore})
}

const (
	// usageFreshness is how old the newest sample may be and still be "now".
	usageFreshness = 5 * time.Minute
	// historyWindow is the span the detail's history covers.
	historyWindow = time.Hour
)

// Usage is a guest's latest reading. The disk and network figures are rates
// between the two newest samples, whose columns are counters.
type Usage struct {
	CPU          float64 `json:"cpu"`
	MemoryUsed   int64   `json:"memory_used"`
	MemoryTotal  int64   `json:"memory_total"`
	DiskReadBps  int64   `json:"disk_read_bps"`
	DiskWriteBps int64   `json:"disk_write_bps"`
	NetInBps     int64   `json:"net_in_bps"`
	NetOutBps    int64   `json:"net_out_bps"`
}

// HistoryPoint is one 30 second average.
type HistoryPoint struct {
	T          time.Time `json:"t"`
	CPU        float64   `json:"cpu"`
	MemoryUsed int64     `json:"memory_used"`
}

// MachineItem is one machine of the list.
type MachineItem struct {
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
	Usage *Usage `json:"usage"`
	// Gone is the failed restore that removed the machine, until staff resolve it; else null.
	Gone *RestoreView `json:"gone"`
}

// RestoreView is all a portal user learns of a restore: its state, when it began, the time of
// the backup it restores and how it ended ("" while it has not). Nothing of where the backup was.
type RestoreView struct {
	State      string `json:"state"`
	StartedAt  string `json:"started_at"`
	BackupTime string `json:"backup_time"`
	Outcome    string `json:"outcome"`
	// Attention is true while the machine waits for its provider: power, Check and Restore answer
	// needs_provider. False otherwise, a retryable failed restore included.
	Attention bool `json:"attention"`
	// ProviderTold is true once staff were sent a notice about it: only then may a page say so.
	ProviderTold bool `json:"provider_told"`
}

// MachineDetail is one machine's page.
type MachineDetail struct {
	MachineItem
	SnapshotLimit   int  `json:"snapshot_limit"`
	MemorySnapshots bool `json:"memory_snapshots"`
	// Restore is the open own-backup restore, else the latest; null when the machine has had none.
	Restore *RestoreView `json:"restore"`
	// History is the last hour, oldest first; empty when the machine is not available.
	History []HistoryPoint `json:"history"`

	// Only while the machine is available.
	CPUCount      *int32  `json:"cpu_count,omitempty"`
	MemoryBytes   *int64  `json:"memory_bytes,omitempty"`
	DiskBytes     *int64  `json:"disk_bytes,omitempty"`
	UptimeSeconds *int64  `json:"uptime_seconds,omitempty"`
	OS            *string `json:"os,omitempty"`
}

// usageFromSamples turns one guest's samples (newest first) into its usage, or nil
// when it has none or the newest is older than the freshness window. The network
// rates come from the two newest samples; each disk rate from the two newest whose
// counter was really read: a sample flagged disk_unreported carries a counter
// forward, and a zero on a guest showing CPU or memory is a counter PVE never
// reported (the alert engine and the metric series read them the same way).
func usageFromSamples(rows []db.ListPortalVMLatestSamplesRow, now time.Time) *Usage {
	if len(rows) == 0 || now.Sub(rows[0].SampleTime) > usageFreshness {
		return nil
	}
	latest := rows[0]
	u := &Usage{CPU: latest.CpuUsage, MemoryUsed: latest.MemUsed, MemoryTotal: latest.MemTotal}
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
func usageFor(ctx context.Context, r Readings, guests []GuestWindow, now time.Time) map[uuid.UUID]*Usage {
	out := map[uuid.UUID]*Usage{}
	if len(guests) == 0 {
		return out
	}
	rows, err := r.LatestSamples(ctx, guests, now.Add(-usageFreshness))
	if err != nil {
		slog.Warn("portal usage: reading the samples failed", "error", err)
		return out
	}
	byGuest := map[uuid.UUID][]db.ListPortalVMLatestSamplesRow{}
	for _, row := range rows {
		byGuest[row.VmID] = append(byGuest[row.VmID], row)
	}
	for id, samples := range byGuest {
		out[id] = usageFromSamples(samples, now)
	}
	return out
}

// historyFor is the last hour of a guest's CPU and memory, oldest first, at most 120
// points; empty (never nil) when there are none or the read failed.
func historyFor(ctx context.Context, r Readings, g GuestWindow, now time.Time) []HistoryPoint {
	points := []HistoryPoint{}
	rows, err := r.History(ctx, g.VMID, now.Add(-historyWindow), g.NotBefore)
	if err != nil {
		slog.Warn("portal history: reading the samples failed", "error", err)
		return points
	}
	for i := len(rows) - 1; i >= 0 && len(points) < 120; i-- { // the query is newest first
		points = append(points, HistoryPoint{T: rows[i].BucketTime.UTC(), CPU: rows[i].Cpu, MemoryUsed: int64(math.Round(rows[i].MemUsed))})
	}
	return points
}

// RestoreViewOf is a machine's restore as the portal shows it: the open one, else the latest,
// else nil.
func RestoreViewOf(a Access) *RestoreView {
	r := a.Restore
	if r == nil {
		return nil
	}
	return &RestoreView{
		State: r.State, StartedAt: r.StartedAt.UTC().Format(time.RFC3339), BackupTime: r.BackupTime.UTC().Format(time.RFC3339), Outcome: r.Outcome, Attention: a.RestoreNeedsProvider(), ProviderTold: a.ProviderTold,
	}
}

// ItemOf is a machine as the list shows it, without its usage.
func ItemOf(a Access) MachineItem {
	item := MachineItem{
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
	if a.State == ReviewNeeded {
		item.State = "review"
	}
	for _, p := range a.Effective() {
		item.Permissions = append(item.Permissions, string(p))
	}
	if g, err := a.Guest(); err == nil {
		item.Name, item.State, item.Available = GuestDisplayName(g.Name), g.Status, true
	}
	if a.Gone() {
		item.Gone = RestoreViewOf(a)
	}
	return item
}

// Detail is one machine's page as the person whose access a is sees it.
func Detail(ctx context.Context, r Readings, a Access, now time.Time) MachineDetail {
	detail := MachineDetail{
		MachineItem:     ItemOf(a),
		SnapshotLimit:   a.SnapshotLimit,
		MemorySnapshots: a.MemorySnapshots,
		Restore:         RestoreViewOf(a),
		History:         []HistoryPoint{},
	}
	if g, err := a.Guest(); err == nil {
		window := GuestWindow{VMID: g.ID, NotBefore: a.HistoryFrom()}
		detail.Usage = usageFor(ctx, r, []GuestWindow{window}, now)[g.ID]
		detail.History = historyFor(ctx, r, window, now)
		os := g.Ostype
		if os == "" {
			os = g.ConfigOstype
		}
		detail.CPUCount, detail.MemoryBytes, detail.DiskBytes = &g.CpuCount, &g.MemTotal, &g.DiskTotal
		detail.UptimeSeconds, detail.OS = &g.Uptime, &os
	}
	return detail
}

// MachineList is a person's machines as List read them.
type MachineList struct {
	Items []MachineItem
	// Clusters is the clusters of the machines listed: the portal socket rebuilds the
	// list on their messages.
	Clusters []uuid.UUID
	// Detached is the detaches the read made, for the caller to audit: they happened
	// even when List failed.
	Detached []*DetachedError
}

// List is the machines the person owns or was added to. Identity is decided per machine
// (Load), so a record whose guest changed is left out. err is a failed read of the
// records or of one machine's access; the caller answers it as unavailable.
func List(ctx context.Context, d Directory, userID uuid.UUID, now time.Time) (MachineList, error) {
	var out MachineList
	rows, err := d.ListMachines(ctx, userID)
	if err != nil {
		return out, fmt.Errorf("listing the machines: %w", err)
	}
	items := make([]MachineItem, 0, len(rows))
	clusters := map[uuid.UUID]bool{}
	var guests []GuestWindow
	guestOf := map[uuid.UUID]uuid.UUID{} // machine id -> its guest row
	for _, row := range rows {
		a, err := d.Load(ctx, userID, row.ID)
		if err != nil {
			if errors.Is(err, ErrNoAccess) {
				var de *DetachedError
				if errors.As(err, &de) {
					out.Detached = append(out.Detached, de)
				}
				continue
			}
			return out, fmt.Errorf("the access check of machine %s: %w", row.ID, err)
		}
		items = append(items, ItemOf(a))
		if !clusters[a.ClusterID] {
			clusters[a.ClusterID] = true
			out.Clusters = append(out.Clusters, a.ClusterID)
		}
		if g, err := a.Guest(); err == nil {
			guests = append(guests, GuestWindow{VMID: g.ID, NotBefore: a.HistoryFrom()})
			guestOf[a.MachineID] = g.ID
		}
	}
	usage := usageFor(ctx, d, guests, now)
	for i := range items {
		if id, ok := guestOf[items[i].ID]; ok {
			items[i].Usage = usage[id]
		}
	}
	out.Items = items
	return out, nil
}

// The audit row of a detach the caller's read made: the system as actor (the person
// did nothing but ask), the machine's cluster, so a cluster-scoped auditor sees it,
// and DetachAuditDetails. The REST gate and the portal socket write the same row.
const (
	AuditResourceMachine = "portal_machine"
	AuditActionDetached  = "portal_machine_detached"
)

// DetachAuditDetails is the details of a detach's audit row: which guest replaced
// which, by which rule, and who asked.
func DetachAuditDetails(requestedBy uuid.UUID, e *DetachedError) (json.RawMessage, error) {
	details, err := json.Marshal(e.AuditDetails(requestedBy))
	if err != nil {
		return nil, fmt.Errorf("encoding the detach details: %w", err)
	}
	return details, nil
}
