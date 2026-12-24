package handlers

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sync/singleflight"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/audit"
	"github.com/bigjakk/nexara/internal/auth"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/portal"
	"github.com/bigjakk/nexara/internal/proxmox"
)

const (
	// portalSnapshotPrefix starts every name the portal gives a snapshot: with the "-" and the
	// timestamp the name is 22 characters, well inside Proxmox's 40.
	portalSnapshotPrefix = "portal"
	// portalSnapshotDescriptionMax is the most characters of a description that are kept.
	portalSnapshotDescriptionMax = 200
	// portalSnapshotPendingTTL is how long a request's pending row may wait for its snapshot to show in
	// Proxmox's listing; a row older than that was left by a request that never dispatched.
	portalSnapshotPendingTTL = 10 * time.Minute
	// portalSnapshotBudget bounds each read of the guest.
	portalSnapshotBudget = 15 * time.Second
	// portalSnapshotListTTL is how long one guest's listing is reused, whoever asks.
	portalSnapshotListTTL = 3 * time.Second
	// portalSnapshotClockSkew is how far past the tenure start a snapshot with no record must be
	// timed: the node's clock and the database's differ.
	portalSnapshotClockSkew = 2 * time.Minute
	// portalSnapshotInFlight is how long a snapshot task counts as running when the collector has not closed it.
	portalSnapshotInFlight = 10 * time.Minute
	// portalSnapshotMachineBudget is how many snapshot actions one machine takes a minute, whoever asks.
	portalSnapshotMachineBudget = 10
)

// portalSnapshotTaskTypes are the worker types of a guest's snapshot tasks.
var portalSnapshotTaskTypes = []string{"qmsnapshot", "qmdelsnapshot", "qmrollback", "vzsnapshot", "vzdelsnapshot", "vzrollback"}

// portalSnapshotStore is the database side of the snapshot routes.
type portalSnapshotStore interface {
	// MinFreePct is the install's free-space floor for a snapshot, in percent.
	MinFreePct(ctx context.Context) (int, error)
	// Pools are the storage rows of one node.
	Pools(ctx context.Context, nodeID uuid.UUID) ([]db.StoragePool, error)
	Rows(ctx context.Context, machineID uuid.UUID) ([]db.ListPortalSnapshotsRow, error)
	// Reserve takes one slot of the machine's limit with a pending row: under the machine's row
	// lock, so two requests cannot both take the last one.
	Reserve(ctx context.Context, machineID, userID uuid.UUID, name string, limit int) (portalReservation, error)
	// InFlight reports whether a snapshot task of the guest is still running.
	InFlight(ctx context.Context, guest db.Vm) (bool, error)
	MarkPresent(ctx context.Context, machineID uuid.UUID, name string) error
	Remove(ctx context.Context, machineID uuid.UUID, name string) error
}

type portalReservation int

const (
	portalReserved portalReservation = iota
	portalAtLimit
	portalNameTaken
)

// portalSnapshotBackend is the Proxmox side. Nothing it returns reaches a portal user: the
// handler answers with fixed words. Create, Rollback and Delete record the task and the audit row.
type portalSnapshotBackend interface {
	// Snapshots is the live listing; reads for one machine's guest share one call and its answer
	// is kept a few seconds.
	// fresh bypasses the kept answer.
	Snapshots(c fiber.Ctx, machineID uuid.UUID, guest db.Vm, fresh bool) ([]proxmox.Snapshot, error)
	// Config is the guest's configuration as it is now (current=1), a VM's or a container's.
	Config(c fiber.Ctx, guest db.Vm) (proxmox.VMConfig, error)
	// PendingConfig is the configuration with the changes still pending on a running guest merged in.
	PendingConfig(c fiber.Ctx, guest db.Vm) (proxmox.VMConfig, error)
	// SnapshotConfig is the configuration one snapshot holds.
	SnapshotConfig(c fiber.Ctx, guest db.Vm, name string) (proxmox.VMConfig, error)
	// CanSnapshot is Proxmox's own feature check.
	CanSnapshot(c fiber.Ctx, guest db.Vm) (bool, error)
	Create(c fiber.Ctx, guest db.Vm, params proxmox.SnapshotParams) error
	// Rollback puts keep back once the rollback has finished.
	Rollback(c fiber.Ctx, guest db.Vm, name string, keep portalRollbackKeep) error
	Delete(c fiber.Ctx, guest db.Vm, name string) error
}

// PortalSnapshotHandler serves a machine's snapshot routes.
type PortalSnapshotHandler struct {
	store   portalSnapshotStore
	backend portalSnapshotBackend
	now     func() time.Time

	// actions counts each machine's snapshot actions in the current minute, in this process:
	// the per-user limiter alone lets several people on one machine add up.
	mu      sync.Mutex
	actions map[uuid.UUID]portalActionWindow
}

type portalActionWindow struct {
	start time.Time
	n     int
}

// spend counts one action of the machine and reports whether it is within its budget.
func (h *PortalSnapshotHandler) spend(machineID uuid.UUID) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := h.now()
	if h.actions == nil || len(h.actions) > 4096 {
		h.actions = map[uuid.UUID]portalActionWindow{}
	}
	w := h.actions[machineID]
	if now.Sub(w.start) >= time.Minute {
		w = portalActionWindow{start: now}
	}
	w.n++
	h.actions[machineID] = w
	return w.n <= portalSnapshotMachineBudget
}

// NewPortalSnapshotHandler creates the handler over the database and Proxmox.
func NewPortalSnapshotHandler(pool *pgxpool.Pool, queries *db.Queries, encryptionKey string, eventPub *events.Publisher) *PortalSnapshotHandler {
	return &PortalSnapshotHandler{
		store: portalSnapshotDB{pool: pool, q: queries},
		backend: &portalSnapshotProxmox{
			guests: &portalGuestBackend{queries: queries, encryptionKey: encryptionKey, eventPub: eventPub},
			q:      queries, pub: eventPub,
		},
		now: time.Now,
	}
}

// --- the database store ---

type portalSnapshotDB struct {
	pool *pgxpool.Pool
	q    *db.Queries
}

func (s portalSnapshotDB) MinFreePct(ctx context.Context) (int, error) {
	d, err := portal.LoadDefaults(ctx, s.q)
	return d.MinFreePct, err
}

func (s portalSnapshotDB) Pools(ctx context.Context, nodeID uuid.UUID) ([]db.StoragePool, error) {
	return s.q.ListStoragePoolsByNode(ctx, nodeID)
}

func (s portalSnapshotDB) Rows(ctx context.Context, machineID uuid.UUID) ([]db.ListPortalSnapshotsRow, error) {
	return s.q.ListPortalSnapshots(ctx, machineID)
}

func (s portalSnapshotDB) MarkPresent(ctx context.Context, machineID uuid.UUID, name string) error {
	return s.q.MarkPortalSnapshotPresent(ctx, db.MarkPortalSnapshotPresentParams{MachineID: machineID, Name: name})
}

func (s portalSnapshotDB) Remove(ctx context.Context, machineID uuid.UUID, name string) error {
	return s.q.DeletePortalSnapshot(ctx, db.DeletePortalSnapshotParams{MachineID: machineID, Name: name})
}

func (s portalSnapshotDB) InFlight(ctx context.Context, guest db.Vm) (bool, error) {
	n, err := s.q.CountRunningGuestPowerTasks(ctx, db.CountRunningGuestPowerTasksParams{
		ClusterID: guest.ClusterID, Vmid: pgtype.Int4{Int32: guest.Vmid, Valid: true},
		Since: time.Now().Add(-portalSnapshotInFlight), TaskTypes: portalSnapshotTaskTypes,
	})
	return n > 0, err
}

func (s portalSnapshotDB) Reserve(ctx context.Context, machineID, userID uuid.UUID, name string, limit int) (portalReservation, error) {
	return reservePortalSnapshot(ctx, s.pool, s.q, machineID, userID, name, limit)
}

// ReservePortalSnapshot takes one slot of a machine's snapshot limit with a pending row, under
// the machine's row lock: it reports false when the machine is at its limit or already holds a
// snapshot of that name. It is the portal's own step, exported for the database test.
func ReservePortalSnapshot(ctx context.Context, pool *pgxpool.Pool, q *db.Queries, machineID, userID uuid.UUID, name string, limit int) (bool, error) {
	r, err := reservePortalSnapshot(ctx, pool, q, machineID, userID, name, limit)
	return r == portalReserved, err
}

func reservePortalSnapshot(ctx context.Context, pool *pgxpool.Pool, q *db.Queries, machineID, userID uuid.UUID, name string, limit int) (portalReservation, error) {
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return 0, fmt.Errorf("begin snapshot reservation: %w", err)
	}
	defer func() {
		rbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if rbErr := tx.Rollback(rbCtx); rbErr != nil && !errors.Is(rbErr, pgx.ErrTxClosed) {
			slog.Warn("portal snapshot: rollback failed", "error", rbErr)
		}
	}()
	q = q.WithTx(tx)
	if _, err := q.LockPortalMachineForSnapshot(ctx, machineID); err != nil {
		return 0, fmt.Errorf("lock portal machine: %w", err)
	}
	n, err := q.CountPortalSnapshots(ctx, machineID)
	if err != nil {
		return 0, fmt.Errorf("count portal snapshots: %w", err)
	}
	if n >= int64(limit) {
		return portalAtLimit, nil
	}
	rows, err := q.InsertPendingPortalSnapshot(ctx, db.InsertPendingPortalSnapshotParams{MachineID: machineID, Name: name, CreatedBy: userID})
	if err != nil {
		return 0, fmt.Errorf("insert pending portal snapshot: %w", err)
	}
	if rows == 0 {
		return portalNameTaken, nil
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("commit snapshot reservation: %w", err)
	}
	return portalReserved, nil
}

// --- the Proxmox backend ---

type portalSnapshotProxmox struct {
	guests *portalGuestBackend
	q      *db.Queries
	pub    *events.Publisher

	// reads shares one listing read among the requests for a guest that arrive while it runs, and
	// lists is what it found, kept portalSnapshotListTTL: polling cannot make the node work harder.
	reads singleflight.Group
	mu    sync.Mutex
	lists map[string]portalKeptListing
}

type portalKeptListing struct {
	at   time.Time
	snap []proxmox.Snapshot
	err  error
}

func (b *portalSnapshotProxmox) kept(key string) (portalKeptListing, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	hit, ok := b.lists[key]
	return hit, ok && time.Since(hit.at) < portalSnapshotListTTL
}

func (b *portalSnapshotProxmox) Snapshots(c fiber.Ctx, machineID uuid.UUID, guest db.Vm, fresh bool) ([]proxmox.Snapshot, error) {
	key := portalInterfacesKey(machineID, guest) // the machine and the guest's own identity
	if hit, ok := b.kept(key); ok && !fresh {
		return hit.snap, hit.err
	}
	node, _, px, err := b.guests.resolve(c, guest) // in this request: the read below outlives it
	if err != nil {
		return nil, err
	}
	ch := b.reads.DoChan(key, func() (any, error) {
		if hit, ok := b.kept(key); ok && !fresh {
			return hit.snap, hit.err
		}
		ctx, cancel := context.WithTimeout(context.Background(), portalSnapshotBudget)
		defer cancel()
		var snaps []proxmox.Snapshot
		var err error
		if guest.Type == "lxc" {
			snaps, err = px.ListCTSnapshots(ctx, node.Name, int(guest.Vmid))
		} else {
			snaps, err = px.ListVMSnapshots(ctx, node.Name, int(guest.Vmid))
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.lists == nil || len(b.lists) > 4096 {
			b.lists = map[string]portalKeptListing{}
		}
		b.lists[key] = portalKeptListing{at: time.Now(), snap: snaps, err: err}
		return snaps, err
	})
	select {
	case r := <-ch:
		if r.Err != nil {
			return nil, r.Err
		}
		snaps, _ := r.Val.([]proxmox.Snapshot)
		return snaps, nil
	case <-c.Context().Done():
		return nil, c.Context().Err()
	}
}

func (b *portalSnapshotProxmox) Config(c fiber.Ctx, guest db.Vm) (proxmox.VMConfig, error) {
	node, _, px, err := b.guests.resolve(c, guest)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(c.Context(), portalSnapshotBudget)
	defer cancel()
	if guest.Type == "lxc" {
		return px.GetCTCurrentConfig(ctx, node.Name, int(guest.Vmid))
	}
	return px.GetVMCurrentConfig(ctx, node.Name, int(guest.Vmid))
}

func (b *portalSnapshotProxmox) PendingConfig(c fiber.Ctx, guest db.Vm) (proxmox.VMConfig, error) {
	node, _, px, err := b.guests.resolve(c, guest)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(c.Context(), portalSnapshotBudget)
	defer cancel()
	if guest.Type == "lxc" {
		return px.GetCTConfig(ctx, node.Name, int(guest.Vmid))
	}
	return px.GetVMConfig(ctx, node.Name, int(guest.Vmid))
}

func (b *portalSnapshotProxmox) SnapshotConfig(c fiber.Ctx, guest db.Vm, name string) (proxmox.VMConfig, error) {
	node, _, px, err := b.guests.resolve(c, guest)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(c.Context(), portalSnapshotBudget)
	defer cancel()
	kind := proxmox.QemuSnapshot
	if guest.Type == "lxc" {
		kind = proxmox.LXCSnapshot
	}
	return px.GetGuestSnapshotConfig(ctx, node.Name, kind, int(guest.Vmid), name)
}

func (b *portalSnapshotProxmox) CanSnapshot(c fiber.Ctx, guest db.Vm) (bool, error) {
	node, _, px, err := b.guests.resolve(c, guest)
	if err != nil {
		return false, err
	}
	ctx, cancel := context.WithTimeout(c.Context(), portalSnapshotBudget)
	defer cancel()
	if guest.Type == "lxc" {
		return px.GetCTSnapshotFeature(ctx, node.Name, int(guest.Vmid))
	}
	return px.GetVMSnapshotFeature(ctx, node.Name, int(guest.Vmid))
}

// portalSnapshotCall is what one snapshot action needs of its guest: the node, the cluster and
// a client, and the audit names of the guest's kind.
type portalSnapshotCall struct {
	px           *proxmox.Client
	node         db.Node
	cluster      db.Cluster
	resourceType string
}

func (b *portalSnapshotProxmox) call(c fiber.Ctx, guest db.Vm) (portalSnapshotCall, error) {
	node, cluster, px, err := b.guests.resolve(c, guest)
	rt := "vm"
	if guest.Type == "lxc" {
		rt = "container"
	}
	return portalSnapshotCall{px: px, node: node, cluster: cluster, resourceType: rt}, err
}

// refused records a request that never became a task: it still happened, so staff see it on the
// guest's History, without Proxmox's text (that stays in the log).
func (b *portalSnapshotProxmox) refused(c fiber.Ctx, guest db.Vm, call portalSnapshotCall, action, name string) {
	details, _ := json.Marshal(map[string]any{"vmid": guest.Vmid, "via": "portal", "outcome": "refused", "snap_name": name})
	AuditLog(c, b.q, b.pub, ClusterUUID(guest.ClusterID), call.resourceType, guest.ID.String(), action+"_failed", details)
}

// tracked is the TrackTask record of a dispatched action (the request's user is the actor).
func (b *portalSnapshotProxmox) tracked(c fiber.Ctx, guest db.Vm, call portalSnapshotCall, action, name, upid string, extra map[string]any) TrackTaskParams {
	extra["vmid"], extra["snap_name"], extra["via"] = guest.Vmid, name, "portal"
	b.pub.ClusterEvent(c.Context(), call.cluster.ID.String(), events.KindVMStateChange, call.resourceType, guest.ID.String(), action)
	return TrackTaskParams{
		ClusterID: call.cluster.ID, Node: call.node.Name, ResourceType: call.resourceType,
		ResourceID: guest.ID.String(), ResourceName: guest.Name, Action: action, UPID: upid,
		Description: guestActionDesc(action, guest), Extra: extra,
	}
}

func (b *portalSnapshotProxmox) Create(c fiber.Ctx, guest db.Vm, params proxmox.SnapshotParams) error {
	call, err := b.call(c, guest)
	var upid string
	if err == nil {
		if guest.Type == "lxc" {
			upid, err = call.px.CreateCTSnapshot(c.Context(), call.node.Name, int(guest.Vmid), params)
		} else {
			upid, err = call.px.CreateVMSnapshot(c.Context(), call.node.Name, int(guest.Vmid), params)
		}
	}
	if err != nil {
		b.refused(c, guest, call, "snapshot_create", params.SnapName)
		return err
	}
	TrackTask(c, b.q, b.pub, b.tracked(c, guest, call, "snapshot_create", params.SnapName, upid, map[string]any{"memory": params.VMState}))
	return nil
}

func (b *portalSnapshotProxmox) Rollback(c fiber.Ctx, guest db.Vm, name string, keep portalRollbackKeep) error {
	call, err := b.call(c, guest)
	var upid string
	if err == nil {
		if guest.Type == "lxc" {
			upid, err = call.px.RollbackCTSnapshot(c.Context(), call.node.Name, int(guest.Vmid), name, proxmox.SnapshotRollbackParams{})
		} else {
			upid, err = call.px.RollbackVMSnapshot(c.Context(), call.node.Name, int(guest.Vmid), name, proxmox.SnapshotRollbackParams{})
		}
	}
	if err != nil {
		b.refused(c, guest, call, "snapshot_rollback", name)
		return err
	}
	TrackTask(c, b.q, b.pub, b.tracked(c, guest, call, "snapshot_rollback", name, upid, map[string]any{}))
	ctx, cancel := context.WithTimeout(context.Background(), rollbackKeepWait)
	go func() {
		defer cancel()
		defer func() {
			if r := recover(); r != nil {
				slog.Error("portal snapshot: putting the provider's settings back after a rollback panicked", "vmid", guest.Vmid, "panic", r)
			}
		}()
		if err := putBackAfterRollback(ctx, call.px, guest.Type, call.node.Name, upid, int(guest.Vmid), keep, rollbackKeepPoll); err != nil {
			slog.Warn("portal snapshot: putting the provider's settings back after a rollback failed", "vmid", guest.Vmid, "upid", upid, "error", err)
			b.notPutBack(guest, call, name)
		}
	}()
	return nil
}

// portalRollbackKeep is the provider's, read just before a rollback that would replace it with the
// snapshot's, and the snapshot's. The CD-ROM drives are nil for a container.
type portalRollbackKeep struct {
	Tags, SnapshotTags     string
	CDROMs, SnapshotCDROMs *portal.CDROMs
}

// portalRollbackKeepOf reads it. view has the pending changes in it: a removed drive may still wait there
// for the VM to stop.
func portalRollbackKeepOf(guestType string, view, snap proxmox.VMConfig) portalRollbackKeep {
	keep := portalRollbackKeep{Tags: portalConfigText(view, "tags"), SnapshotTags: portalConfigText(snap, "tags")}
	if guestType != "lxc" {
		now, old := portal.CDROMsOf(view), portal.CDROMsOf(snap)
		keep.CDROMs, keep.SnapshotCDROMs = &now, &old
	}
	return keep
}

// How long putting them back waits for the rollback's task, how often the task is read meanwhile, and how
// often a failed write is tried, the wait doubling from the poll's: six minutes in all.
const (
	rollbackKeepWait  = 30 * time.Minute
	rollbackKeepPoll  = 3 * time.Second
	rollbackKeepTries = 8
)

// portalRollbackClient is what putBackAfterRollback reads and writes.
type portalRollbackClient interface {
	GetTaskStatus(ctx context.Context, node, upid string) (*proxmox.TaskStatus, error)
	GetVMConfig(ctx context.Context, node string, vmid int) (proxmox.VMConfig, error)
	GetCTConfig(ctx context.Context, node string, vmid int) (proxmox.VMConfig, error)
	SetVMConfig(ctx context.Context, node string, vmid int, fields map[string]string) error
	SetContainerConfig(ctx context.Context, node string, vmid int, fields map[string]string) error
}

// notPutBack tells staff that the guest was left with the snapshot's tags or CD-ROM drives.
func (b *portalSnapshotProxmox) notPutBack(guest db.Vm, call portalSnapshotCall, name string) {
	ctx, cancel := context.WithTimeout(context.Background(), portalSnapshotBudget)
	defer cancel()
	details, _ := json.Marshal(map[string]any{"vmid": guest.Vmid, "via": "portal", "snap_name": name})
	if err := audit.Write(ctx, b.q, b.pub, db.InsertAuditLogParams{
		ClusterID: ClusterUUID(guest.ClusterID), UserID: pgtype.UUID{Bytes: auth.SystemUserID, Valid: true},
		ResourceType: call.resourceType, ResourceID: guest.ID.String(), Action: "portal_rollback_put_back_failed", Details: details,
	}); err != nil {
		slog.Error("portal snapshot: writing an audit row failed", "vmid", guest.Vmid, "error", err)
	}
}

// putBackAfterRollback puts the provider's tags and CD-ROM drives back once a customer's rollback has
// ended: Proxmox keeps the guest's description through a rollback but takes the rest of the snapshot's
// configuration, which would undo the provider's later changes (a restore puts them back too: portalrestore).
// So does one that failed starting the VM; one that failed before finds nothing to write. Only a value
// that is still the snapshot's is written, so an edit made since stays. The error is what kept it from
// finishing.
func putBackAfterRollback(ctx context.Context, px portalRollbackClient, guestType, node, upid string, vmid int, keep portalRollbackKeep, poll time.Duration) error {
	getConfig, setConfig := px.GetVMConfig, px.SetVMConfig
	if guestType == "lxc" {
		getConfig, setConfig = px.GetCTConfig, px.SetContainerConfig
	}
	read := func() (proxmox.VMConfig, error) { return getConfig(ctx, node, vmid) }
	write := func(fields map[string]string) error { return setConfig(ctx, node, vmid, fields) }
	pause := func(d time.Duration) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(d):
			return nil
		}
	}
	for {
		if st, err := px.GetTaskStatus(ctx, node, upid); err == nil && st.Status == "stopped" {
			break
		}
		if pause(poll) != nil {
			return errors.New("the rollback did not end in time")
		}
	}
	left := []func() error{func() error { return putBackTags(read, write, keep) }}
	if keep.CDROMs != nil {
		left = append(left, func() error { return keep.CDROMs.PutBack(keep.SnapshotCDROMs, read, write) })
	}
	var edited error // what somebody edited is left; the other part is still put back
	for try, wait := 1, poll; ; try, wait = try+1, wait*2 {
		var refused error
		left = slices.DeleteFunc(left, func(putBack func() error) bool {
			err := putBack()
			if errors.Is(err, portal.ErrEditedMeanwhile) {
				edited = err
				return true
			}
			refused = cmp.Or(refused, err)
			return err == nil
		})
		if len(left) == 0 || try == rollbackKeepTries || pause(wait) != nil {
			return cmp.Or(refused, edited)
		}
	}
}

func putBackTags(read func() (proxmox.VMConfig, error), write func(map[string]string) error, keep portalRollbackKeep) error {
	cfg, err := read()
	if err != nil {
		return err
	}
	fields := map[string]string{"tags": keep.Tags}
	switch have := portalConfigText(cfg, "tags"); {
	case have == keep.Tags:
		return nil
	case have != keep.SnapshotTags:
		return portal.ErrEditedMeanwhile
	case keep.Tags == "":
		fields = map[string]string{"delete": "tags"}
	}
	if d := portalConfigDigest(cfg); d != "" {
		fields["digest"] = d
	}
	return write(fields)
}

func (b *portalSnapshotProxmox) Delete(c fiber.Ctx, guest db.Vm, name string) error {
	call, err := b.call(c, guest)
	var upid string
	if err == nil {
		if guest.Type == "lxc" {
			upid, err = call.px.DeleteCTSnapshot(c.Context(), call.node.Name, int(guest.Vmid), name, proxmox.SnapshotDeleteParams{})
		} else {
			upid, err = call.px.DeleteVMSnapshot(c.Context(), call.node.Name, int(guest.Vmid), name, proxmox.SnapshotDeleteParams{})
		}
	}
	if err != nil {
		b.refused(c, guest, call, "snapshot_delete", name)
		return err
	}
	TrackTask(c, b.q, b.pub, b.tracked(c, guest, call, "snapshot_delete", name, upid, map[string]any{}))
	return nil
}

// --- rules that need no I/O ---

// portalSnapshotReconcile says what a listing does to the machine's rows. Provenance is by name:
// the portal names every snapshot it takes with a prefix nothing else may use (see
// reservedSnapshotNameError). A listed row stays, and a pending one becomes present. A row
// that is not listed is dropped: a present one at once, a pending one once it is older than the
// TTL. A row that changed state within the last minute (Settling, by the database's clock) is never dropped, whatever the
// listing says, since another replica may hold a listing older than that change. owned is the
// names that are the portal's own snapshots.
func portalSnapshotReconcile(rows []db.ListPortalSnapshotsRow, live map[string]bool, now time.Time) (keep []db.ListPortalSnapshotsRow, mark, drop []string, owned map[string]bool) {
	owned = map[string]bool{}
	for _, r := range rows {
		switch {
		case live[r.Name]:
			owned[r.Name] = true
			if r.State == "pending" {
				mark = append(mark, r.Name)
			}
			keep = append(keep, r)
		case r.Settling,
			r.State == "pending" && now.Sub(r.CreatedAt) <= portalSnapshotPendingTTL:
			keep = append(keep, r)
		default:
			drop = append(drop, r.Name)
		}
	}
	return keep, mark, drop, owned
}

type portalSpace int

const (
	portalSpaceOK portalSpace = iota
	portalSpaceLow
	portalSpaceUnknown
)

// portalGuestStorages is the storage of each of the guest's disks, from its configuration. A
// passthrough device and a CD-ROM have none that counts.
func portalGuestStorages(cfg proxmox.VMConfig) []string {
	var out []string
	for key, raw := range cfg {
		val, ok := raw.(string)
		if !ok || !volumeKeyRE.MatchString(key) || strings.Contains(val, "media=cdrom") {
			continue
		}
		if s := proxmox.VolumeStorage(val); s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	slices.Sort(out)
	return out
}

// portalVMStateStorage is the storage a snapshot with memory writes its state to, as qemu-server's
// find_vmstate_storage picks it: the configuration's vmstatestorage; else, among the storages the
// disks use that take vm-state, a shared one over a local one and a file-based one over another;
// else local.
func portalVMStateStorage(cfg proxmox.VMConfig, pools []db.StoragePool) string {
	if s, ok := cfg["vmstatestorage"].(string); ok && s != "" {
		return s
	}
	var shared, local string
	for _, name := range portalGuestStorages(cfg) {
		i := slices.IndexFunc(pools, func(p db.StoragePool) bool { return p.Storage == name })
		if i < 0 {
			continue
		}
		p := pools[i]
		if portalStorageExcludesVMState(p.Content) {
			continue
		}
		dst := &local
		if p.Shared {
			dst = &shared
		}
		if *dst == "" || slices.Contains([]string{"dir", "nfs", "cifs", "glusterfs", "cephfs"}, p.Type) {
			*dst = name
		}
	}
	return cmp.Or(shared, local, "local")
}

// portalStorageExcludesVMState is storage_excludes_vmstate: a storage that takes disk images but
// not the state. "images" takes the state too, so only one listing vm-vol (a container's raw
// volume, a disk-image kind that is not "images") without images or vm-state is excluded.
func portalStorageExcludesVMState(content string) bool {
	takesState := hasContent(content, "vm-state") || hasContent(content, "images")
	takesImages := takesState || hasContent(content, "vm-vol")
	return takesImages && !takesState
}

func hasContent(list, kind string) bool {
	return slices.Contains(strings.Split(list, ","), kind)
}

// portalSnapshotSpace judges every storage the guest's disks sit on, and with memory the one
// its state goes to, on the guest's node: each needs at least minFreePct percent free. A storage
// the inventory cannot vouch for (no row, not active, no size) is unknown; a definite shortage
// wins over an unknown.
func portalSnapshotSpace(cfg proxmox.VMConfig, pools []db.StoragePool, minFreePct int, memory bool) portalSpace {
	verdict := portalSpaceOK
	names := portalGuestStorages(cfg)
	if memory {
		if s := portalVMStateStorage(cfg, pools); !slices.Contains(names, s) {
			names = append(names, s)
		}
	}
	for _, name := range names {
		switch portalPoolSpace(pools, name, minFreePct) {
		case portalSpaceUnknown:
			verdict = portalSpaceUnknown
		case portalSpaceLow:
			return portalSpaceLow
		}
	}
	return verdict
}

// portalPoolSpace judges one storage by its inventory row: unknown with no row, not active or no
// size, low when under minFreePct percent free, else ok.
func portalPoolSpace(pools []db.StoragePool, name string, minFreePct int) portalSpace {
	i := slices.IndexFunc(pools, func(p db.StoragePool) bool { return p.Storage == name })
	if i < 0 || !pools[i].Active || pools[i].Total <= 0 {
		return portalSpaceUnknown
	}
	// avail/total < minFree/100, without a division.
	if pools[i].Avail*100 < int64(minFreePct)*pools[i].Total {
		return portalSpaceLow
	}
	return portalSpaceOK
}

// portalRollbackNeedsNewest reports whether one of the guest's disks sits on a storage that
// can roll back to the newest snapshot only (ZFS).
func portalRollbackNeedsNewest(cfg proxmox.VMConfig, pools []db.StoragePool) bool {
	for _, name := range portalGuestStorages(cfg) {
		if i := slices.IndexFunc(pools, func(p db.StoragePool) bool { return p.Storage == name }); i >= 0 && pools[i].Type == "zfspool" {
			return true
		}
	}
	return false
}

// portalSnapshotDescription is a description as it is kept: control characters removed,
// trimmed, and cut to portalSnapshotDescriptionMax characters.
func portalSnapshotDescription(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, ""))
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > portalSnapshotDescriptionMax {
		s = string([]rune(s)[:portalSnapshotDescriptionMax])
	}
	return strings.TrimSpace(s)
}

// reservedSnapshotNameError refuses a snapshot name the portal keeps for itself: it tells the
// portal's snapshots from the provider's by that prefix alone.
func reservedSnapshotNameError(name string) error {
	if strings.HasPrefix(strings.ToLower(name), portalSnapshotPrefix+"-") {
		return fiber.NewError(fiber.StatusBadRequest, `Snapshot names starting with "portal-" are reserved for the customer portal`)
	}
	return nil
}

// --- the answers ---

func portalSnapshotUnavailable() error {
	return slugError{err: fiber.NewError(fiber.StatusServiceUnavailable, "Snapshots are unavailable right now"), slug: "unavailable"}
}

func portalSnapshotNotSupported() error {
	return portalConflict("not_supported", "Snapshots aren't available for this machine")
}

func portalSnapshotTooMany() error {
	return slugError{err: fiber.NewError(fiber.StatusTooManyRequests, "This machine has had too many snapshot requests: try again in a minute"), slug: "too_many_requests"}
}

// busy reports whether the machine cannot take a snapshot action now: a Proxmox lock is held or a
// snapshot task of the guest is still running. A read that fails is "unavailable".
func (h *PortalSnapshotHandler) busy(c fiber.Ctx, guest db.Vm) (bool, error) {
	if guest.LockState != "" {
		return true, nil
	}
	running, err := h.store.InFlight(c.Context(), guest)
	if err != nil {
		slog.Error("portal snapshots: reading the running tasks failed", "error", err)
		return false, portalSnapshotUnavailable()
	}
	return running, nil
}

func portalSnapshotBusy() error {
	return portalConflict("machine_busy", "The machine is busy: try again in a minute")
}

// portalSnapshotFailure is what a refused or failed request means to the caller. Proxmox's text
// is read here and goes no further.
func portalSnapshotFailure(err error) error {
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "is locked"):
		return portalSnapshotBusy()
	case strings.Contains(msg, "not most recent"):
		return portalConflict("not_newest", "Only the newest snapshot can be rolled back on this machine")
	}
	return slugError{err: fiber.NewError(fiber.StatusBadGateway, "The request could not be sent: try again in a minute"), slug: "snapshot_failed"}
}

// portalSnapshot is one entry of a machine's list.
type portalSnapshot struct {
	Name        string  `json:"name"`
	Description string  `json:"description"`
	CreatedAt   *string `json:"created_at"`
	Memory      bool    `json:"memory"`
	Source      string  `json:"source"`
	TakenBy     *string `json:"taken_by"`
	Pending     bool    `json:"pending"`
	CanDelete   bool    `json:"can_delete"`
	CanRollback bool    `json:"can_rollback"`

	at time.Time // zero when Proxmox gave no time
}

type portalSnapshotView struct {
	items   []portalSnapshot
	rows    []db.ListPortalSnapshotsRow // what stays after the reconcile
	live    map[string]bool             // the listing's names
	owned   map[string]bool             // the names that are the portal's own snapshots of this tenure
	current map[string]bool             // the names taken during the owner's tenure
	newest  string                      // the snapshot the current state descends from
}

// view reads the machine's rows, then the live listing, reconciles the rows against it and
// builds the list. The rows come first: a drop is decided from rows that already existed when the
// listing was read, so a snapshot dispatched in between is never dropped as "gone".
func (h *PortalSnapshotHandler) view(c fiber.Ctx, a portal.Access, guest db.Vm) (portalSnapshotView, error) {
	rows, err := h.store.Rows(c.Context(), a.MachineID)
	if err != nil {
		slog.Error("portal snapshots: reading the records failed", "machine_id", a.MachineID, "error", err)
		return portalSnapshotView{}, portalSnapshotUnavailable()
	}
	listed, err := h.backend.Snapshots(c, a.MachineID, guest, false)
	if err != nil {
		slog.Warn("portal snapshots: listing failed", "machine_id", a.MachineID, "error", err)
		return portalSnapshotView{}, portalSnapshotUnavailable()
	}
	v := portalSnapshotView{live: map[string]bool{}}
	for _, s := range listed {
		if s.Name == "current" {
			v.newest = s.Parent
			continue
		}
		v.live[s.Name] = true
	}
	keep, mark, drop, owned := portalSnapshotReconcile(rows, v.live, h.now())
	for _, n := range mark {
		if err := h.store.MarkPresent(c.Context(), a.MachineID, n); err != nil {
			slog.Warn("portal snapshots: marking a record present failed", "machine_id", a.MachineID, "error", err)
		}
	}
	for _, n := range drop {
		if err := h.store.Remove(c.Context(), a.MachineID, n); err != nil {
			slog.Warn("portal snapshots: dropping a record failed", "machine_id", a.MachineID, "error", err)
		}
	}
	// A snapshot from before the owner's tenure began was the previous tenant's: it is the provider's
	// here, and neither it nor a record from then counts or can be acted on. One with a record is
	// of this tenure when the record is, both by the database's clock. One without is when its time,
	// the node's clock, is past the tenure start by portalSnapshotClockSkew, so a node running ahead
	// cannot pass the previous tenant's last snapshots; one with no time is not.
	tenure := a.HandedOverAt
	byName := map[string]db.ListPortalSnapshotsRow{}
	for _, r := range keep {
		byName[r.Name] = r
	}
	v.current = map[string]bool{}
	for _, s := range listed {
		if s.Name == "current" {
			continue
		}
		if r, ok := byName[s.Name]; ok {
			v.current[s.Name] = !r.CreatedAt.Before(tenure)
		} else {
			v.current[s.Name] = s.SnapTime > 0 && !time.Unix(s.SnapTime, 0).Before(tenure.Add(portalSnapshotClockSkew))
		}
	}
	v.rows = slices.DeleteFunc(slices.Clone(keep), func(r db.ListPortalSnapshotsRow) bool { return r.CreatedAt.Before(tenure) })
	v.owned = map[string]bool{}
	for _, r := range v.rows {
		v.owned[r.Name] = owned[r.Name] && v.current[r.Name]
	}
	caller, _ := c.Locals("user_id").(uuid.UUID)
	canDelete, canRollback := a.Holds(portal.SnapshotDelete), a.Holds(portal.SnapshotRollback)
	for _, s := range listed {
		if s.Name == "current" {
			continue
		}
		// A provider's description is its own: only the portal's snapshots carry theirs.
		item := portalSnapshot{Name: s.Name, Memory: s.VMState != 0, Source: "provider", CanRollback: v.current[s.Name] && canRollback}
		if s.SnapTime > 0 {
			item.at = time.Unix(s.SnapTime, 0).UTC()
			t := item.at.Format(time.RFC3339)
			item.CreatedAt = &t
		}
		if v.owned[s.Name] {
			item.Description, item.Source, item.CanDelete = s.Description, "portal", canDelete
			item.TakenBy = takenBy(byName[s.Name], caller)
		}
		v.items = append(v.items, item)
	}
	for _, r := range v.rows {
		if _, listed := v.live[r.Name]; listed {
			continue
		}
		t := r.CreatedAt.UTC().Format(time.RFC3339)
		v.items = append(v.items, portalSnapshot{
			Name: r.Name, CreatedAt: &t, Source: "portal", TakenBy: takenBy(r, caller), Pending: true, at: r.CreatedAt,
		})
	}
	slices.SortStableFunc(v.items, func(x, y portalSnapshot) int {
		if d := y.at.Compare(x.at); d != 0 {
			return d
		}
		return strings.Compare(x.Name, y.Name)
	})
	if v.items == nil {
		v.items = []portalSnapshot{}
	}
	return v, nil
}

// takenBy is who took a snapshot: "you", the address of the account while it is still the owner
// or one of the people (the query leaves it empty otherwise), or nobody.
func takenBy(r db.ListPortalSnapshotsRow, caller uuid.UUID) *string {
	switch {
	case r.CreatedBy.Valid && uuid.UUID(r.CreatedBy.Bytes) == caller:
		you := "you"
		return &you
	case r.CreatedByEmail != "":
		email := r.CreatedByEmail
		return &email
	}
	return nil
}

// pools reads the guest's node's storage rows; a read that fails is "unavailable".
func (h *PortalSnapshotHandler) pools(c fiber.Ctx, guest db.Vm) ([]db.StoragePool, error) {
	pools, err := h.store.Pools(c.Context(), guest.NodeID)
	if err != nil {
		slog.Error("portal snapshots: reading the storage inventory failed", "error", err)
		return nil, portalSnapshotUnavailable()
	}
	return pools, nil
}

// supported asks whether the guest can snapshot at all: Proxmox's own feature check, and for a
// VM also its disks (a raw image on file storage, a passthrough device). cfg is the VM's
// configuration, nil for a container.
func (h *PortalSnapshotHandler) supported(c fiber.Ctx, guest db.Vm, pools []db.StoragePool) (bool, proxmox.VMConfig, error) {
	if guest.Template {
		return false, nil, nil
	}
	ok, err := h.backend.CanSnapshot(c, guest)
	if err != nil {
		slog.Warn("portal snapshots: the feature check failed", "error", err)
		return false, nil, portalSnapshotUnavailable()
	}
	if guest.Type == "lxc" {
		return ok, nil, nil
	}
	cfg, err := h.backend.Config(c, guest)
	if err != nil {
		slog.Warn("portal snapshots: reading the configuration failed", "error", err)
		return false, nil, portalSnapshotUnavailable()
	}
	types := map[string]string{}
	for _, p := range pools {
		types[p.Storage] = p.Type
	}
	return ok && len(snapshotBlockingVolumes(cfg, types)) == 0, cfg, nil
}

// List handles GET /api/v1/portal/machines/:machine_id/snapshots.
func (h *PortalSnapshotHandler) List(c fiber.Ctx, _ *apischema.Params) error {
	a, guest, err := portalGuestFor(c, portal.SnapshotRead)
	if err != nil {
		return err
	}
	memoryAllowed := a.MemorySnapshots && guest.Type != "lxc"
	pools, err := h.pools(c, guest)
	if err != nil {
		return err
	}
	ok, _, err := h.supported(c, guest, pools)
	if err != nil {
		return err
	}
	if !ok {
		rows, err := h.store.Rows(c.Context(), a.MachineID)
		if err != nil {
			slog.Error("portal snapshots: reading the records failed", "machine_id", a.MachineID, "error", err)
			return portalSnapshotUnavailable()
		}
		used := 0
		for _, r := range rows { // this tenure's only
			if !r.CreatedAt.Before(a.HandedOverAt) {
				used++
			}
		}
		return c.JSON(fiber.Map{"supported": false, "limit": a.SnapshotLimit, "used": used, "memory_allowed": memoryAllowed, "items": []portalSnapshot{}})
	}
	v, err := h.view(c, a, guest)
	if err != nil {
		return err
	}
	return c.JSON(fiber.Map{"supported": true, "limit": a.SnapshotLimit, "used": len(v.rows), "memory_allowed": memoryAllowed, "items": v.items})
}

// Create handles POST /api/v1/portal/machines/:machine_id/snapshots. The refusals come in the
// order of PORTAL-PLAN.md section 7.5; the limit is decided again under the machine's row lock
// when the slot is taken, and no lock is held across the Proxmox call.
func (h *PortalSnapshotHandler) Create(c fiber.Ctx, p *apischema.Params) error {
	a, guest, err := portalGuestFor(c, portal.SnapshotCreate)
	if err != nil {
		return err
	}
	if a.RestoreOpen() {
		return portalRestoreRunning()
	}
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return fiber.NewError(fiber.StatusUnauthorized, "Authentication required")
	}
	if !h.spend(a.MachineID) {
		return portalSnapshotTooMany()
	}
	description, _ := p.OptString("description")
	memory, _ := p.OptBool("memory")

	v, err := h.view(c, a, guest) // also frees the slots of snapshots that are gone
	if err != nil {
		return err
	}
	if len(v.rows) >= a.SnapshotLimit {
		return portalConflict("snapshot_limit", "This machine has reached its snapshot limit")
	}
	if memory && (guest.Type == "lxc" || !a.MemorySnapshots) {
		return portalConflict("memory_not_allowed", "Snapshots with memory aren't allowed on this machine")
	}
	pools, err := h.pools(c, guest)
	if err != nil {
		return err
	}
	capable, cfg, err := h.supported(c, guest, pools)
	if err != nil {
		return err
	}
	if !capable {
		return portalSnapshotNotSupported()
	}
	if cfg == nil { // a container: the disks come from its configuration
		if cfg, err = h.backend.Config(c, guest); err != nil {
			slog.Warn("portal snapshots: reading the configuration failed", "error", err)
			return portalSnapshotUnavailable()
		}
	}
	minFree, err := h.store.MinFreePct(c.Context())
	if err != nil {
		slog.Error("portal snapshots: reading the free-space floor failed", "error", err)
		return portalSnapshotUnavailable()
	}
	switch portalSnapshotSpace(cfg, pools, minFree, memory) {
	case portalSpaceLow:
		return portalConflict("low_space", "There isn't enough free space for a snapshot right now")
	case portalSpaceUnknown:
		return portalSnapshotUnavailable()
	}
	if busy, err := h.busy(c, guest); busy || err != nil {
		return cmp.Or(err, portalSnapshotBusy())
	}

	name := proxmox.TimestampedSnapshotName(portalSnapshotPrefix, h.now())
	// Proxmox has a snapshot of that name already? A listing no older than this request tells.
	fresh, err := h.backend.Snapshots(c, a.MachineID, guest, true)
	if err != nil {
		slog.Warn("portal snapshots: listing failed", "machine_id", a.MachineID, "error", err)
		return portalSnapshotUnavailable()
	}
	if slices.ContainsFunc(fresh, func(s proxmox.Snapshot) bool { return s.Name == name }) {
		return portalSnapshotBusy()
	}
	res, err := h.store.Reserve(c.Context(), a.MachineID, userID, name, a.SnapshotLimit)
	if err != nil {
		slog.Error("portal snapshots: taking a slot failed", "machine_id", a.MachineID, "error", err)
		return portalSnapshotUnavailable()
	}
	switch res {
	case portalAtLimit:
		return portalConflict("snapshot_limit", "This machine has reached its snapshot limit")
	case portalNameTaken: // a second request in the same second
		return portalSnapshotBusy()
	}
	err = h.backend.Create(c, guest, proxmox.SnapshotParams{
		SnapName: name, Description: portalSnapshotDescription(description), VMState: memory,
	})
	if err != nil {
		slog.Warn("portal snapshots: the snapshot could not be taken", "machine_id", a.MachineID, "error", err)
		if portal.DispatchAmbiguous(err) {
			// The request may have reached Proxmox: the row stays, and a listing settles it.
			return portalSnapshotFailure(err)
		}
		// The slot goes back: Proxmox said no.
		if rmErr := h.store.Remove(context.WithoutCancel(c.Context()), a.MachineID, name); rmErr != nil {
			slog.Error("portal snapshots: freeing the slot failed", "machine_id", a.MachineID, "error", rmErr)
		}
		return portalSnapshotFailure(err)
	}
	return c.Status(fiber.StatusAccepted).JSON(fiber.Map{"status": "requested", "name": name})
}

// existing is the snapshot :name names, which must be in the live listing, and the view it was found in.
func (h *PortalSnapshotHandler) existing(c fiber.Ctx, p *apischema.Params, perm portal.Permission) (portal.Access, db.Vm, string, portalSnapshotView, error) {
	a, guest, err := portalGuestFor(c, perm)
	if err != nil {
		return a, guest, "", portalSnapshotView{}, err
	}
	if a.RestoreOpen() {
		return a, guest, "", portalSnapshotView{}, portalRestoreRunning()
	}
	// A rollback to a snapshot with memory starts the machine: it would get around the hold.
	if perm == portal.SnapshotRollback && a.RestoreNeedsProvider() {
		return a, guest, "", portalSnapshotView{}, portalRestoreRefusal(portal.CodeNeedsProvider, "Ask your provider: the last restore needs their attention.")
	}
	if !h.spend(a.MachineID) {
		return a, guest, "", portalSnapshotView{}, portalSnapshotTooMany()
	}
	name := p.String("name")
	v, err := h.view(c, a, guest)
	if err != nil {
		return a, guest, name, v, err
	}
	if _, listed := v.live[name]; !listed {
		return a, guest, name, v, slugError{err: fiber.NewError(fiber.StatusNotFound, "That snapshot doesn't exist"), slug: "snapshot_not_found"}
	}
	if !v.current[name] {
		return a, guest, name, v, slugError{err: fiber.NewError(fiber.StatusForbidden, "Snapshots from before this machine was yours can't be rolled back or deleted here."), slug: "previous_tenure"}
	}
	return a, guest, name, v, nil
}

// Rollback handles POST /api/v1/portal/machines/:machine_id/snapshots/:name/rollback; any snapshot,
// whoever took it, unless it would undo a change the provider made to the machine's settings.
func (h *PortalSnapshotHandler) Rollback(c fiber.Ctx, p *apischema.Params) error {
	a, guest, name, v, err := h.existing(c, p, portal.SnapshotRollback)
	if err != nil {
		return err
	}
	if guest.Template {
		return portalSnapshotNotSupported()
	}
	if busy, err := h.busy(c, guest); busy || err != nil {
		return cmp.Or(err, portalSnapshotBusy())
	}
	// Proxmox restores the snapshot's whole configuration, not only its disks.
	cur, err := h.backend.Config(c, guest)
	if err != nil {
		slog.Warn("portal snapshots: reading the configuration failed", "machine_id", a.MachineID, "error", err)
		return portalSnapshotUnavailable()
	}
	pending, err := h.backend.PendingConfig(c, guest)
	if err != nil {
		slog.Warn("portal snapshots: reading the pending configuration failed", "machine_id", a.MachineID, "error", err)
		return portalSnapshotUnavailable()
	}
	snap, err := h.backend.SnapshotConfig(c, guest, name)
	if err != nil {
		slog.Warn("portal snapshots: reading the snapshot's configuration failed", "machine_id", a.MachineID, "error", err)
		return portalSnapshotUnavailable()
	}
	if portal.ConfigChanged(snap, cur) || portal.ConfigChanged(snap, pending) { // the pending view holds what a running guest has not applied yet
		return portalConflict("config_changed", "This snapshot is from before your provider changed the machine's settings, so it can't be rolled back here.")
	}
	if name != v.newest && v.newest != "" {
		pools, err := h.pools(c, guest)
		if err != nil {
			return err
		}
		if portalRollbackNeedsNewest(cur, pools) {
			return portalConflict("not_newest", "Only the newest snapshot can be rolled back on this machine")
		}
	}
	if err := h.backend.Rollback(c, guest, name, portalRollbackKeepOf(guest.Type, pending, snap)); err != nil {
		slog.Warn("portal snapshots: the rollback could not be sent", "machine_id", a.MachineID, "error", err)
		return portalSnapshotFailure(err)
	}
	return c.Status(fiber.StatusAccepted).JSON(fiber.Map{"status": "requested"})
}

// Delete handles DELETE /api/v1/portal/machines/:machine_id/snapshots/:name; only a snapshot taken
// in the portal. Its record goes when a listing no longer has the snapshot.
func (h *PortalSnapshotHandler) Delete(c fiber.Ctx, p *apischema.Params) error {
	a, guest, name, v, err := h.existing(c, p, portal.SnapshotDelete)
	if err != nil {
		return err
	}
	if !v.owned[name] {
		return slugError{err: fiber.NewError(fiber.StatusForbidden, "Snapshots your provider took can't be deleted here"), slug: "provider_snapshot"}
	}
	if busy, err := h.busy(c, guest); busy || err != nil {
		return cmp.Or(err, portalSnapshotBusy())
	}
	if err := h.backend.Delete(c, guest, name); err != nil {
		slog.Warn("portal snapshots: the delete could not be sent", "machine_id", a.MachineID, "error", err)
		return portalSnapshotFailure(err)
	}
	return c.Status(fiber.StatusAccepted).JSON(fiber.Map{"status": "requested"})
}
