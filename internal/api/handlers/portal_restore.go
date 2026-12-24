package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/portal"
	"github.com/bigjakk/nexara/internal/portalrestore"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// The customer's own-backup restore: Check and Restore (PORTAL-BACKUP-RESTORE-PLAN.md §7, §8.2, §8.3).
// Nothing of the backend reaches an answer: every refusal is one of the fixed codes below, and the
// precise reason goes only to the staff audit row (portal_restore_refused, details.reason).

const (
	// portalRestoreReadBudget bounds each live read of the guest, portalRestoreExtractBudget the
	// read of the backup's configuration.
	portalRestoreReadBudget    = 15 * time.Second
	portalRestoreExtractBudget = 20 * time.Second
	// portalRestoreFirewallBudget bounds the whole firewall read: options, rules, aliases and the IP sets.
	portalRestoreFirewallBudget = 30 * time.Second
)

// portalRestoreAnswers are the customer's refusals: status and text per code, fixed. The two
// "text" cells of the plan's table that only describe a cap (too_many_restores, restores_busy) are
// worded here.
var portalRestoreAnswers = map[portal.Code]struct {
	status int
	text   string
}{
	portal.CodeBackupNotFound:     {fiber.StatusNotFound, "The backup is not offered for this machine now"},
	portal.CodeMachineRunning:     {fiber.StatusConflict, "Shut the machine down first"},
	portal.CodeMachineBusy:        {fiber.StatusConflict, "The machine is busy: try again in a minute"},
	codeRestoreRunning:            {fiber.StatusConflict, "A restore is already running"},
	portal.CodeChangedSinceBackup: {fiber.StatusConflict, "Your provider changed the machine since this backup. Ask them to restore it"},
	portal.CodeProviderSnapshots:  {fiber.StatusConflict, "Your provider has a snapshot of this machine. Ask them before restoring"},
	portal.CodeNeedsProvider:      {fiber.StatusConflict, "Ask your provider to restore this backup"},
	portal.CodeUnavailableNow:     {fiber.StatusConflict, "Restores are unavailable right now"},
	portal.CodeBackupUnavailable:  {fiber.StatusConflict, "This backup can't be restored"},
	codeConfirmMismatch:           {fiber.StatusUnprocessableEntity, "The typed name does not match"},
	codeTooManyRestores:           {fiber.StatusTooManyRequests, "You have reached the day's limit of restores for this machine"},
	codeRestoresBusy:              {fiber.StatusTooManyRequests, "Restores are busy right now: try again later"},
	codeBackupDeleting:            {fiber.StatusConflict, "This backup is being deleted"},
	portal.CodeCheckFailed:        {fiber.StatusServiceUnavailable, "Something could not be read: try again later"},
}

// The codes of the restore routes that internal/portal's RestoreCheck does not produce.
const (
	codeRestoreRunning  portal.Code = "restore_running"
	codeConfirmMismatch portal.Code = "confirm_mismatch"
	codeTooManyRestores portal.Code = "too_many_restores"
	codeRestoresBusy    portal.Code = "restores_busy"
	// codeBackupDeleting: the chosen backup is a portal-made one whose delete is under way.
	codeBackupDeleting portal.Code = "backup_deleting"
)

// portalRestoreRefusal is the one fixed answer of a code.
func portalRestoreRefusal(code portal.Code, text ...string) error {
	a, ok := portalRestoreAnswers[code]
	if !ok {
		code, a = portal.CodeCheckFailed, portalRestoreAnswers[portal.CodeCheckFailed]
	}
	if len(text) > 0 {
		a.text = text[0]
	}
	// Written out so every status the route can send is a named one.
	var fe *fiber.Error
	switch a.status {
	case fiber.StatusNotFound:
		fe = fiber.NewError(fiber.StatusNotFound, a.text)
	case fiber.StatusUnprocessableEntity:
		fe = fiber.NewError(fiber.StatusUnprocessableEntity, a.text)
	case fiber.StatusTooManyRequests:
		fe = fiber.NewError(fiber.StatusTooManyRequests, a.text)
	case fiber.StatusServiceUnavailable:
		fe = fiber.NewError(fiber.StatusServiceUnavailable, a.text)
	default:
		fe = fiber.NewError(fiber.StatusConflict, a.text)
	}
	return slugError{err: fe, slug: string(code)}
}

// portalRestoreRunning is the answer of every action that collides with an open restore.
func portalRestoreRunning() error { return portalRestoreRefusal(codeRestoreRunning) }

// The staff reasons of the claim's and the route's own refusals (RestoreCheck has its own).
const (
	reasonOpenRestore     = "open_restore"
	reasonMoved           = "machine_moved"
	reasonNeedsAttention  = "restore_needs_attention"
	reasonFirewallDiffers = "firewall_differs_from_prior"
	reasonOwnerBusy       = "owner_restore_open"
	reasonBackupOpen      = "portal_backup_open"
	reasonBackupDeleting  = "backup_being_deleted"
	reasonRestoresOff     = "restores_off"
	reasonDayLimit        = "day_limit"
	reasonClusterBusy     = "cluster_cap"
	reasonBackupGone      = "backup_not_found"
	reasonVerifyFailed    = "verification_failed"
	reasonBackupChanged   = "backup_config_changed"
	reasonBackupUnread    = "backup_config_unread"
	reasonRead            = "read_failed"
	reasonFirewallRead    = "firewall_unread"
	reasonLastLook        = "changed_before_dispatch"
	reasonProxmoxRefused  = "proxmox_refused"
)

// portalRestoreClaim is what a claim needs.
type portalRestoreClaim struct {
	ClusterID  uuid.UUID // where the request found the guest
	Vmid       int32
	MachineID  uuid.UUID
	UserID     uuid.UUID
	BackupID   uuid.UUID
	BackupTime time.Time
	Volid      string
	Node       string
	// Storage and KeyNode place the chosen backup as the portal's own backups are keyed: a restore
	// refuses while it is being deleted.
	Storage, KeyNode string
	Concurrency      int // the install's cap on open portal restores per cluster
}

// portalClaim is a claim's outcome: the new row, or the refusal.
type portalClaim struct {
	ID     uuid.UUID
	Code   portal.Code // "" when claimed
	Reason string
}

// portalRestoreStore is the database side of Check and Restore.
type portalRestoreStore interface {
	portalBackupStore
	Defaults(ctx context.Context) (portal.Defaults, error)
	Pools(ctx context.Context, nodeID uuid.UUID) ([]db.StoragePool, error)
	SnapshotRows(ctx context.Context, machineID uuid.UUID) ([]db.ListPortalSnapshotsRow, error)
	// PlaceholderBefore is the facts of the live config the machine's newest finished restore
	// replaced, when that restore left the placeholder (failed_empty); nil otherwise.
	PlaceholderBefore(ctx context.Context, machineID uuid.UUID) (*portalrestore.Before, error)
	// Claim takes the machine's restore slot under the machine's row lock and the owner's and the
	// cluster's advisory locks, or says which cap refused.
	Claim(ctx context.Context, in portalRestoreClaim) (portalClaim, error)
	// Dispatching moves the claim to dispatching and stores before: the engine owns the row from here.
	Dispatching(ctx context.Context, id uuid.UUID, before []byte) error
	Running(ctx context.Context, id uuid.UUID, upid string) error
	// Release deletes a claim that came to nothing; never a row that holds a task.
	Release(ctx context.Context, id uuid.UUID) error
	// RereadFacts hides a backup whose configuration changed until the facts pass reads it again.
	RereadFacts(ctx context.Context, clusterID, factsID uuid.UUID) error
	// Reload is the caller's access as it is now: the last look reads the record again.
	Reload(ctx context.Context, userID, machineID uuid.UUID) (portal.Access, error)
	// NeedsProvider is whether the machine waits for staff (the flag, bar the retry over a verified placeholder).
	NeedsProvider(ctx context.Context, machineID uuid.UUID) (bool, error)
}

// portalRestoreBackend is the Proxmox and audit side. Nothing it returns reaches a portal user. Each
// read bounds itself.
type portalRestoreBackend interface {
	// Status is the guest's run state, read now.
	Status(c fiber.Ctx, guest db.Vm) (string, error)
	// Config is the configuration as it is (current=1), PendingConfig with the pending changes merged in.
	Config(c fiber.Ctx, guest db.Vm) (proxmox.VMConfig, error)
	PendingConfig(c fiber.Ctx, guest db.Vm) (proxmox.VMConfig, error)
	Snapshots(c fiber.Ctx, guest db.Vm) ([]proxmox.Snapshot, error)
	HA(c fiber.Ctx, guest db.Vm) (*portal.RestoreHA, error)
	Firewall(c fiber.Ctx, guest db.Vm) (portalrestore.Firewall, error)
	// ExtractConfig reads the backup's configuration through the guest's node.
	ExtractConfig(c fiber.Ctx, guest db.Vm, volid string) (string, error)
	// Dispatch sends the restore to the guest's node and records its task (TrackTask).
	Dispatch(c fiber.Ctx, guest db.Vm, params proxmox.RestoreParams, extra map[string]any) (upid string, err error)
	// Audit files one row on the guest.
	Audit(c fiber.Ctx, guest db.Vm, action string, details map[string]any)
}

// PortalRestoreHandler serves Check and Restore.
type PortalRestoreHandler struct {
	store   portalRestoreStore
	backend portalRestoreBackend
}

// NewPortalRestoreHandler creates the handler over the database and Proxmox.
func NewPortalRestoreHandler(pool *pgxpool.Pool, queries *db.Queries, encryptionKey string, eventPub *events.Publisher) *PortalRestoreHandler {
	return &PortalRestoreHandler{
		store: portalRestoreDB{pool: pool, Queries: queries},
		backend: &portalRestoreProxmox{
			guests: &portalGuestBackend{queries: queries, encryptionKey: encryptionKey, eventPub: eventPub},
			q:      queries, pub: eventPub,
		},
	}
}

// --- the database store ---

type portalRestoreDB struct {
	pool *pgxpool.Pool
	*db.Queries
}

func (s portalRestoreDB) Defaults(ctx context.Context) (portal.Defaults, error) {
	return portal.LoadDefaults(ctx, s.Queries)
}

func (s portalRestoreDB) Pools(ctx context.Context, nodeID uuid.UUID) ([]db.StoragePool, error) {
	return s.ListStoragePoolsByNode(ctx, nodeID)
}

func (s portalRestoreDB) SnapshotRows(ctx context.Context, machineID uuid.UUID) ([]db.ListPortalSnapshotsRow, error) {
	return s.ListPortalSnapshots(ctx, machineID)
}

func (s portalRestoreDB) PlaceholderBefore(ctx context.Context, machineID uuid.UUID) (*portalrestore.Before, error) {
	row, err := s.GetLatestFinishedPortalRestore(ctx, machineID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the latest restore: %w", err)
	}
	if row.Outcome != "failed_empty" {
		return nil, nil
	}
	b, perr := portalrestore.ParseBefore(row.Before)
	if perr != nil {
		return nil, nil // nothing to compare against: the check then asks the provider
	}
	return &b, nil
}

func (s portalRestoreDB) Dispatching(ctx context.Context, id uuid.UUID, before []byte) error {
	n, err := s.SetPortalRestoreDispatching(ctx, db.SetPortalRestoreDispatchingParams{ID: id, Before: before})
	if err != nil {
		return fmt.Errorf("mark the restore dispatching: %w", err)
	}
	if n == 0 {
		return errors.New("the restore claim is gone")
	}
	return nil
}

func (s portalRestoreDB) Running(ctx context.Context, id uuid.UUID, upid string) error {
	n, err := s.SetPortalRestoreRunning(ctx, db.SetPortalRestoreRunningParams{ID: id, Upid: upid})
	if err != nil {
		return fmt.Errorf("mark the restore running: %w", err)
	}
	if n == 0 {
		return errors.New("the restore row is no longer dispatching")
	}
	return nil
}

func (s portalRestoreDB) Release(ctx context.Context, id uuid.UUID) error {
	_, err := s.DeletePortalRestoreClaim(ctx, id)
	return err
}

func (s portalRestoreDB) RereadFacts(ctx context.Context, clusterID, factsID uuid.UUID) error {
	_, err := s.MarkBackupFactsForReread(ctx, db.MarkBackupFactsForRereadParams{ID: factsID, ClusterID: clusterID})
	return err
}

func (s portalRestoreDB) NeedsProvider(ctx context.Context, machineID uuid.UUID) (bool, error) {
	return s.GetPortalRestoreNeedsProvider(ctx, machineID)
}

func (s portalRestoreDB) Reload(ctx context.Context, userID, machineID uuid.UUID) (portal.Access, error) {
	return portal.Load(ctx, s.Queries, userID, machineID)
}

// Claim is the restore's one transaction (plan §8.3 step 2): the machine's row lock, then the owner's
// and the cluster's advisory locks (always in that order), then the caps, then the row. Nothing is held
// across a Proxmox call.
func (s portalRestoreDB) Claim(ctx context.Context, in portalRestoreClaim) (portalClaim, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return portalClaim{}, fmt.Errorf("begin restore claim: %w", err)
	}
	defer func() {
		rbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if rbErr := tx.Rollback(rbCtx); rbErr != nil && !errors.Is(rbErr, pgx.ErrTxClosed) {
			slog.Warn("portal restore: rollback failed", "error", rbErr)
		}
	}()
	out, err := claimPortalRestore(ctx, s.WithTx(tx), in)
	if err != nil || out.Code != "" {
		return out, err
	}
	if err := tx.Commit(ctx); err != nil {
		return portalClaim{}, fmt.Errorf("commit restore claim: %w", err)
	}
	return out, nil
}

// portalClaimTx is the queries a claim runs inside its transaction.
type portalClaimTx interface {
	LockPortalMachineForRestore(ctx context.Context, machineID uuid.UUID) (db.LockPortalMachineForRestoreRow, error)
	LockPortalRestoreOwner(ctx context.Context, ownerID string) error
	LockPortalRestoreCluster(ctx context.Context, clusterID string) error
	DeleteStalePortalRestoreClaims(ctx context.Context, clusterID uuid.UUID) (int64, error)
	CountPortalRestoreSlots(ctx context.Context, arg db.CountPortalRestoreSlotsParams) (db.CountPortalRestoreSlotsRow, error)
	InsertPortalRestoreClaim(ctx context.Context, arg db.InsertPortalRestoreClaimParams) (uuid.UUID, error)
	GetPortalBackupBlocksRestore(ctx context.Context, arg db.GetPortalBackupBlocksRestoreParams) (db.GetPortalBackupBlocksRestoreRow, error)
}

// claimPortalRestore decides the caps in the plan's order and inserts the checking row. It is the
// unit the caps are tested through.
func claimPortalRestore(ctx context.Context, q portalClaimTx, in portalRestoreClaim) (portalClaim, error) {
	m, err := q.LockPortalMachineForRestore(ctx, in.MachineID)
	if errors.Is(err, pgx.ErrNoRows) {
		return portalClaim{Code: portal.CodeMachineBusy, Reason: "record_detached"}, nil
	}
	if err != nil {
		return portalClaim{}, fmt.Errorf("lock the machine: %w", err)
	}
	if m.ClusterID != in.ClusterID || m.Vmid != in.Vmid { // the record has moved since the request resolved it
		return portalClaim{Code: portal.CodeMachineBusy, Reason: reasonMoved}, nil
	}
	owner := uuid.Nil
	if m.OwnerID.Valid {
		owner = uuid.UUID(m.OwnerID.Bytes)
	}
	if err := q.LockPortalRestoreOwner(ctx, owner.String()); err != nil {
		return portalClaim{}, fmt.Errorf("lock the owner: %w", err)
	}
	if err := q.LockPortalRestoreCluster(ctx, m.ClusterID.String()); err != nil {
		return portalClaim{}, fmt.Errorf("lock the cluster: %w", err)
	}
	if _, err := q.DeleteStalePortalRestoreClaims(ctx, m.ClusterID); err != nil {
		return portalClaim{}, fmt.Errorf("drop stale claims: %w", err)
	}
	n, err := q.CountPortalRestoreSlots(ctx, db.CountPortalRestoreSlotsParams{MachineID: m.ID, OwnerID: owner, ClusterID: m.ClusterID})
	if err != nil {
		return portalClaim{}, fmt.Errorf("count restores: %w", err)
	}
	blocks, err := q.GetPortalBackupBlocksRestore(ctx, db.GetPortalBackupBlocksRestoreParams{
		MachineID: m.ID, Storage: in.Storage, KeyNode: in.KeyNode, Volid: in.Volid})
	if err != nil {
		return portalClaim{}, fmt.Errorf("read the machine's own backups: %w", err)
	}
	switch {
	case n.MachineOpen > 0:
		return portalClaim{Code: codeRestoreRunning, Reason: reasonOpenRestore}, nil
	case m.NeedsProvider:
		return portalClaim{Code: portal.CodeNeedsProvider, Reason: reasonNeedsAttention}, nil
	case blocks.BackupOpen: // a backup and a restore never run on a machine at once
		return portalClaim{Code: portal.CodeMachineBusy, Reason: reasonBackupOpen}, nil
	case blocks.BackupDeleting:
		return portalClaim{Code: codeBackupDeleting, Reason: reasonBackupDeleting}, nil
	case n.OwnerOpen > 0:
		return portalClaim{Code: codeRestoresBusy, Reason: reasonOwnerBusy}, nil
	case m.RestoreLimit == 0:
		return portalClaim{Code: portal.CodeNeedsProvider, Reason: reasonRestoresOff}, nil
	case n.Today >= m.RestoreLimit:
		return portalClaim{Code: codeTooManyRestores, Reason: reasonDayLimit}, nil
	case int(n.ClusterOpen) >= in.Concurrency:
		return portalClaim{Code: codeRestoresBusy, Reason: reasonClusterBusy}, nil
	}
	id, err := q.InsertPortalRestoreClaim(ctx, db.InsertPortalRestoreClaimParams{
		MachineID: m.ID, RequestedBy: in.UserID, BackupID: in.BackupID, BackupTime: in.BackupTime, Volid: in.Volid, Node: in.Node,
	})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" { // the one-open-per-machine index
		return portalClaim{Code: codeRestoreRunning, Reason: reasonOpenRestore}, nil
	}
	if err != nil {
		return portalClaim{}, fmt.Errorf("insert the restore claim: %w", err)
	}
	return portalClaim{ID: id}, nil
}

// --- the Proxmox backend ---

type portalRestoreProxmox struct {
	guests *portalGuestBackend
	q      *db.Queries
	pub    *events.Publisher
}

// call is one bounded read of the guest through its node's client.
func portalRestoreRead[T any](b *portalRestoreProxmox, c fiber.Ctx, guest db.Vm, budget time.Duration,
	fn func(ctx context.Context, px *proxmox.Client, node string) (T, error),
) (T, error) {
	var zero T
	node, _, px, err := b.guests.resolve(c, guest)
	if err != nil {
		return zero, err
	}
	ctx, cancel := context.WithTimeout(c.Context(), budget)
	defer cancel()
	return fn(ctx, px, node.Name)
}

func (b *portalRestoreProxmox) Status(c fiber.Ctx, guest db.Vm) (string, error) {
	return portalRestoreRead(b, c, guest, portalRestoreReadBudget, func(ctx context.Context, px *proxmox.Client, node string) (string, error) {
		status, found, err := guestStatusOn(ctx, px, node, int(guest.Vmid), portalContainer(guest))
		if err == nil && !found {
			err = errors.New("the guest is not on its node")
		}
		return status, err
	})
}

// portalContainer is whether the guest is a container: every read and call of a restore has its own
// path for one.
func portalContainer(guest db.Vm) bool { return guest.Type == portal.GuestLXC }

func (b *portalRestoreProxmox) Config(c fiber.Ctx, guest db.Vm) (proxmox.VMConfig, error) {
	return portalRestoreRead(b, c, guest, portalRestoreReadBudget, func(ctx context.Context, px *proxmox.Client, node string) (proxmox.VMConfig, error) {
		if portalContainer(guest) {
			return px.GetCTCurrentConfig(ctx, node, int(guest.Vmid))
		}
		return px.GetVMCurrentConfig(ctx, node, int(guest.Vmid))
	})
}

func (b *portalRestoreProxmox) PendingConfig(c fiber.Ctx, guest db.Vm) (proxmox.VMConfig, error) {
	return portalRestoreRead(b, c, guest, portalRestoreReadBudget, func(ctx context.Context, px *proxmox.Client, node string) (proxmox.VMConfig, error) {
		if portalContainer(guest) {
			return px.GetCTConfig(ctx, node, int(guest.Vmid))
		}
		return px.GetVMConfig(ctx, node, int(guest.Vmid))
	})
}

func (b *portalRestoreProxmox) Snapshots(c fiber.Ctx, guest db.Vm) ([]proxmox.Snapshot, error) {
	return portalRestoreRead(b, c, guest, portalRestoreReadBudget, func(ctx context.Context, px *proxmox.Client, node string) ([]proxmox.Snapshot, error) {
		if portalContainer(guest) {
			return px.ListCTSnapshots(ctx, node, int(guest.Vmid))
		}
		return px.ListVMSnapshots(ctx, node, int(guest.Vmid))
	})
}

func (b *portalRestoreProxmox) HA(c fiber.Ctx, guest db.Vm) (*portal.RestoreHA, error) {
	return portalRestoreRead(b, c, guest, portalRestoreReadBudget, func(ctx context.Context, px *proxmox.Client, _ string) (*portal.RestoreHA, error) {
		resources, err := px.GetHAResources(ctx)
		if err != nil {
			return nil, err
		}
		sid := "vm:" + strconv.Itoa(int(guest.Vmid))
		if portalContainer(guest) {
			sid = "ct:" + strconv.Itoa(int(guest.Vmid))
		}
		for _, r := range resources {
			if r.SID == sid {
				return &portal.RestoreHA{Managed: r.Managed(), Requested: r.State}, nil
			}
		}
		return &portal.RestoreHA{}, nil
	})
}

func (b *portalRestoreProxmox) Firewall(c fiber.Ctx, guest db.Vm) (portalrestore.Firewall, error) {
	return portalRestoreRead(b, c, guest, portalRestoreFirewallBudget, func(ctx context.Context, px *proxmox.Client, node string) (portalrestore.Firewall, error) {
		return portalrestore.ReadFirewall(ctx, px, node, guest.Type, int(guest.Vmid))
	})
}

func (b *portalRestoreProxmox) ExtractConfig(c fiber.Ctx, guest db.Vm, volid string) (string, error) {
	return portalRestoreRead(b, c, guest, portalRestoreExtractBudget, func(ctx context.Context, px *proxmox.Client, node string) (string, error) {
		return px.ExtractBackupConfig(ctx, node, volid)
	})
}

func (b *portalRestoreProxmox) Dispatch(c fiber.Ctx, guest db.Vm, params proxmox.RestoreParams, extra map[string]any) (string, error) {
	node, cluster, px, err := b.guests.resolve(c, guest)
	if err != nil {
		return "", err
	}
	restore := px.RestoreVM
	if portalContainer(guest) {
		restore = px.RestoreCT
	}
	upid, err := restore(c.Context(), node.Name, params)
	if err != nil {
		return "", err
	}
	extra["vmid"], extra["via"] = guest.Vmid, "portal"
	TrackTask(c, b.q, b.pub, TrackTaskParams{
		ClusterID: cluster.ID, Node: node.Name, ResourceType: guestResource(portalContainer(guest)), ResourceID: guest.ID.String(), ResourceName: guest.Name,
		Action: "backup_restored", UPID: upid, Description: guestActionDesc("backup_restored", guest), Extra: extra,
	})
	return upid, nil
}

func (b *portalRestoreProxmox) Audit(c fiber.Ctx, guest db.Vm, action string, details map[string]any) {
	raw, _ := json.Marshal(details)
	AuditLog(c, b.q, b.pub, ClusterUUID(guest.ClusterID), guestResource(portalContainer(guest)), guest.ID.String(), action, raw)
}

// portalRestoreConfirmWord is what the customer types to confirm: the machine's name as the portal
// shows it, or the word restore for a machine with none (a Proxmox default name). Never empty.
func portalRestoreConfirmWord(guest db.Vm) string {
	if name := strings.TrimSpace(portal.GuestDisplayName(guest.Name)); name != "" {
		return name
	}
	return "restore"
}

// portalTruncate cuts text to n bytes at a character boundary, for staff-only audit text.
func portalTruncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "")
}

// portalConfigDigest is the digest Proxmox reports of a configuration read ("" when none).
func portalConfigDigest(cfg proxmox.VMConfig) string { return portalConfigText(cfg, "digest") }

func portalConfigText(cfg proxmox.VMConfig, key string) string {
	if v, ok := cfg[key]; ok && v != nil {
		return fmt.Sprint(v)
	}
	return ""
}

// buildPortalBefore is the guest as the call finds it: the facts of its live configuration (cipassword
// masked there), the description, tags and CD-ROM drives to put back, the digest for the last look, the
// firewall and a container's volumes. pending is that configuration with its pending changes in it: a
// removed CD-ROM drive can still wait there for the VM to stop.
func buildPortalBefore(cfg, pending proxmox.VMConfig, guestType string, fw portalrestore.Firewall) portalrestore.Before {
	b := portalrestore.Before{
		Facts: portal.FactsFromLive(cfg, guestType), Description: portalConfigText(cfg, "description"),
		Tags: portalConfigText(cfg, "tags"), Digest: portalConfigDigest(cfg), Firewall: &fw,
	}
	if guestType == portal.GuestLXC {
		b.Volumes = portalrestore.ContainerVolumes(cfg)
	} else {
		cd := portal.CDROMsOf(pending)
		b.CDROMs = &cd
	}
	return b
}

// --- the routes ---

// portalStorageSpace judges each named storage on the guest's node: unknown without a usable
// inventory row (not active, no size), short when under the floor, else ok. The arithmetic is the
// snapshot's (portalPoolSpace).
func portalStorageSpace(names []string, pools []db.StoragePool, minFreePct int) map[string]portal.SpaceVerdict {
	out := make(map[string]portal.SpaceVerdict, len(names))
	for _, n := range names {
		switch portalPoolSpace(pools, n, minFreePct) {
		case portalSpaceOK:
			out[n] = portal.SpaceOK
		case portalSpaceLow:
			out[n] = portal.SpaceShort
		default:
			out[n] = portal.SpaceUnknown
		}
	}
	return out
}

// restoreRun is one request's working state.
type restoreRun struct {
	c       fiber.Ctx
	a       portal.Access
	guest   db.Vm
	userID  uuid.UUID
	set     portalBackupSet
	backup  portal.ListedBackup
	fact    *db.BackupFact
	restore bool // Restore, not Check
	claim   uuid.UUID
}

// refuse answers a refusal: Restore audits it with the precise reason, Check only answers.
func (h *PortalRestoreHandler) refuse(r *restoreRun, code portal.Code, reason, detail string) error {
	// A Check is a preview: only a refusal that sends the customer to their provider is worth a row.
	toProvider := code == portal.CodeNeedsProvider || code == portal.CodeChangedSinceBackup || code == portal.CodeProviderSnapshots
	if r.restore || toProvider {
		phase := "check"
		if r.restore {
			phase = "restore"
		}
		details := map[string]any{"vmid": r.guest.Vmid, "via": "portal", "phase": phase, "code": string(code), "reason": reason}
		if detail != "" {
			details["detail"] = detail
		}
		h.backend.Audit(r.c, r.guest, "portal_restore_refused", details)
	}
	slog.Info("portal restore: refused", "machine_id", r.a.MachineID, "code", code, "reason", reason)
	return portalRestoreRefusal(code)
}

func (h *PortalRestoreHandler) failedRead(r *restoreRun, what string, err error) error {
	slog.Warn("portal restore: a read failed", "machine_id", r.a.MachineID, "read", what, "error", err)
	return h.refuse(r, portal.CodeCheckFailed, reasonRead, what)
}

// Check handles POST /api/v1/portal/machines/:machine_id/backups/:backup_id/check.
func (h *PortalRestoreHandler) Check(c fiber.Ctx, p *apischema.Params) error {
	return h.run(c, p.String("backup_id"), "", false)
}

// Restore handles POST /api/v1/portal/machines/:machine_id/backups/:backup_id/restore.
func (h *PortalRestoreHandler) Restore(c fiber.Ctx, p *apischema.Params) error {
	return h.run(c, p.String("backup_id"), p.String("confirm_name"), true)
}

func (h *PortalRestoreHandler) run(c fiber.Ctx, backupParam, confirmName string, restore bool) (err error) {
	a, guest, err := portalGuestFor(c, portal.BackupRestore)
	if err != nil {
		return err
	}
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return fiber.NewError(fiber.StatusUnauthorized, "Authentication required")
	}
	r := &restoreRun{c: c, a: a, guest: guest, userID: userID, restore: restore}
	ctx := c.Context()

	// The backup is resolved on every request, through the listing's own eligibility (plan §3 item 3).
	backupID, perr := uuid.Parse(backupParam)
	if perr != nil {
		return portalRestoreRefusal(portal.CodeBackupNotFound)
	}
	if r.set, err = loadPortalBackups(ctx, h.store, a.MachineID, guest); err != nil {
		return err
	}
	for _, b := range r.set.Res.Backups {
		if f := r.set.Facts[b.Key]; f != nil && f.ID == backupID {
			r.backup, r.fact = b, f
			break
		}
	}
	if r.fact == nil {
		return portalRestoreRefusal(portal.CodeBackupNotFound)
	}
	if restore && strings.TrimSpace(confirmName) != portalRestoreConfirmWord(guest) {
		return portalRestoreRefusal(codeConfirmMismatch)
	}
	if r.backup.Status != portal.BackupAvailable {
		return h.refuse(r, portal.CodeBackupUnavailable, reasonVerifyFailed, "")
	}
	if a.RestoreNeedsProvider() { // a restore now would lift the block and hide the failure from staff
		return h.refuse(r, portal.CodeNeedsProvider, reasonNeedsAttention, "")
	}
	if a.RestoreOpen() {
		return h.refuse(r, codeRestoreRunning, reasonOpenRestore, "")
	}
	if !restore && a.RestoreLimit == 0 {
		return h.refuse(r, portal.CodeNeedsProvider, reasonRestoresOff, "")
	}

	defaults, err := h.store.Defaults(ctx)
	if err != nil {
		return h.failedRead(r, "settings", err)
	}
	if restore {
		cl, err := h.store.Claim(ctx, portalRestoreClaim{
			MachineID: a.MachineID, ClusterID: r.guest.ClusterID, Vmid: r.guest.Vmid, UserID: userID, BackupID: backupID, BackupTime: r.backup.Time,
			Volid: r.backup.Key.Volid, Node: r.set.Node.Name, Storage: r.fact.Storage, KeyNode: r.fact.Node,
			Concurrency: defaults.RestoreConcurrency,
		})
		if err != nil {
			slog.Error("portal restore: the claim failed", "machine_id", a.MachineID, "error", err)
			return portalRestoreRefusal(portal.CodeCheckFailed)
		}
		if cl.Code != "" {
			return h.refuse(r, cl.Code, cl.Reason, "")
		}
		r.claim = cl.ID
		// Whatever happens next, a claim that never became a call is deleted, and survives a request
		// that was cancelled: its row would otherwise hold the machine for the stale-claim wait.
		defer func() {
			if r.claim != uuid.Nil {
				if rerr := h.store.Release(context.WithoutCancel(ctx), r.claim); rerr != nil {
					slog.Error("portal restore: releasing a claim failed", "machine_id", a.MachineID, "error", rerr)
				}
			}
		}()
	}

	live, err := h.readLive(r, defaults)
	if err != nil {
		return err
	}
	dec := portal.RestoreCheck(live.input)
	if dec.Refusal != nil {
		return h.refuse(r, dec.Refusal.Code, dec.Refusal.Reason, dec.Refusal.Detail)
	}
	if !restore {
		return c.JSON(fiber.Map{"ok": true, "snapshots": dec.PortalSnapshots})
	}
	return h.dispatch(r, live, dec, defaults)
}

// liveRead is what the checks read of the guest, fresh.
type liveRead struct {
	input   portal.RestoreInput
	current proxmox.VMConfig
	prior   *portalrestore.Before // the failed restore's before, when the guest is its placeholder
}

// readLive reads the guest now (status, configuration current and pending, snapshots, HA, free
// space) and builds the checks' input. A read that fails is check_failed.
func (h *PortalRestoreHandler) readLive(r *restoreRun, d portal.Defaults) (liveRead, error) {
	c, ctx := r.c, r.c.Context()
	var out liveRead
	var err error
	var facts portal.BackupFacts
	if jerr := json.Unmarshal(r.fact.Facts, &facts); jerr != nil {
		return out, h.failedRead(r, "facts", jerr)
	}
	in := portal.RestoreInput{Facts: facts, RecordUID: r.set.Scope.PveUid, GuestType: r.set.Scope.GuestType, VMID: int(r.set.Scope.Vmid)}

	in.Status, err = h.backend.Status(c, r.guest)
	if err != nil {
		return out, h.failedRead(r, "status", err)
	}
	in.Current, err = h.backend.Config(c, r.guest)
	if err != nil {
		return out, h.failedRead(r, "config", err)
	}
	in.Pending, err = h.backend.PendingConfig(c, r.guest)
	if err != nil {
		return out, h.failedRead(r, "pending", err)
	}
	snaps, err := h.backend.Snapshots(c, r.guest)
	if err != nil {
		return out, h.failedRead(r, "snapshots", err)
	}
	rows, err := h.store.SnapshotRows(ctx, r.a.MachineID)
	if err != nil {
		return out, h.failedRead(r, "snapshot records", err)
	}
	// A snapshot is the portal's when this tenure's record names it; the rest are the provider's,
	// the previous owner's portal snapshots included.
	portalOwn := map[string]bool{}
	for _, row := range rows {
		if !row.CreatedAt.Before(r.a.HandedOverAt) {
			portalOwn[row.Name] = true
		}
	}
	in.SnapshotsRead = true
	for _, s := range snaps {
		if s.Name != "current" {
			in.Snapshots = append(in.Snapshots, portal.RestoreSnapshot{Name: s.Name, Portal: portalOwn[s.Name]})
		}
	}
	in.HA, err = h.backend.HA(c, r.guest)
	if err != nil {
		return out, h.failedRead(r, "ha", err)
	}
	prior, err := h.store.PlaceholderBefore(ctx, r.a.MachineID)
	if err != nil {
		return out, h.failedRead(r, "previous restore", err)
	}
	if prior != nil {
		in.Before, out.prior = &prior.Facts, prior
	}
	pools, err := h.store.Pools(ctx, r.guest.NodeID)
	if err != nil {
		return out, h.failedRead(r, "storage inventory", err)
	}
	in.Space = portalStorageSpace(portal.TargetStorages(facts, in.Current, in.Before), pools, d.MinFreePct)
	out.input, out.current = in, in.Current
	return out, nil
}

// dispatch is §8.3 steps 4 to 9, with the claim held.
func (h *PortalRestoreHandler) dispatch(r *restoreRun, live liveRead, dec portal.RestoreDecision, d portal.Defaults) error {
	c, ctx := r.c, r.c.Context()

	// 4. The backup's configuration once more: it must be the one the facts were read from.
	text, err := h.backend.ExtractConfig(c, r.guest, r.backup.Key.Volid)
	if err != nil {
		return h.failedRead(r, "backup configuration", err)
	}
	cfg, perr := portal.ParseBackupConfig(text)
	if perr != nil {
		return h.refuse(r, portal.CodeBackupUnavailable, reasonBackupUnread, "")
	}
	if cfg.RawSHA256 != live.input.Facts.ConfigSHA256 || live.input.Facts.ConfigSHA256 == "" {
		if rerr := h.store.RereadFacts(context.WithoutCancel(ctx), r.set.Scope.ClusterID, r.fact.ID); rerr != nil {
			slog.Warn("portal restore: marking the facts for a re-read failed", "machine_id", r.a.MachineID, "error", rerr)
		}
		return h.refuse(r, portal.CodeBackupUnavailable, reasonBackupChanged, "")
	}

	// 5. before: the guest as it is, with its firewall.
	fw, err := h.backend.Firewall(c, r.guest)
	if err != nil {
		slog.Warn("portal restore: the firewall read failed", "machine_id", r.a.MachineID, "error", err)
		return h.refuse(r, portal.CodeCheckFailed, reasonFirewallRead, "")
	}
	before := buildPortalBefore(live.current, live.input.Pending, r.set.Scope.GuestType, fw)
	if dec.OverPlaceholder && live.prior != nil {
		// Nothing of the guest's firewall may have changed since the failed restore put it back.
		if !fw.Equal(*live.prior.Firewall) {
			return h.refuse(r, portal.CodeNeedsProvider, reasonFirewallDiffers, "")
		}
		before.Firewall = live.prior.Firewall
		// The live configuration is Proxmox's placeholder, not the provider's machine: what finalize puts
		// back is what the failed restore found. The digest and the firewall are the guest's now.
		before.Facts, before.Description, before.Tags = live.prior.Facts, live.prior.Description, live.prior.Tags
		before.CDROMs = live.prior.CDROMs
	}
	rawBefore, err := json.Marshal(before)
	if err != nil {
		return h.failedRead(r, "before", err)
	}

	// 6. The last look, right before the call.
	if code, reason := h.lastLook(r, before); code != "" {
		return h.refuse(r, code, reason, "")
	}

	// 7. Call Proxmox. The row is dispatching during the call and owned by the engine from here.
	if err := h.store.Dispatching(ctx, r.claim, rawBefore); err != nil {
		slog.Error("portal restore: marking the claim dispatching failed", "machine_id", r.a.MachineID, "error", err)
		return portalRestoreRefusal(portal.CodeCheckFailed)
	}
	id := r.claim
	r.claim = uuid.Nil // the engine settles this row now: no cleanup deletes it
	params := proxmox.RestoreParams{VMID: int(r.guest.Vmid), Archive: r.backup.Key.Volid, Storage: dec.Storage, Force: true}
	if d.RestoreBWLimit > 0 {
		bw := d.RestoreBWLimit
		params.BWLimit = &bw
	}
	// restore_id ties the task's audit row to this record (the customer's Activity reads the outcome through it),
	// even when storing the UPID below fails.
	extra := map[string]any{"backup_time": r.backup.Time.UTC().Format(time.RFC3339), "volid": r.backup.Key.Volid, "restore_id": id.String()}
	upid, err := h.backend.Dispatch(c, r.guest, params, extra)
	wctx := context.WithoutCancel(ctx)
	if err != nil {
		slog.Warn("portal restore: the restore could not be sent", "machine_id", r.a.MachineID, "error", err)
		if portal.DispatchAmbiguous(err) {
			// The call may have reached Proxmox: the row stays dispatching and the engine settles it.
			return c.Status(fiber.StatusAccepted).JSON(h.accepted(id, "dispatching", r.backup.Time))
		}
		if rerr := h.store.Release(wctx, id); rerr != nil {
			slog.Error("portal restore: releasing a refused claim failed", "machine_id", r.a.MachineID, "error", rerr)
		}
		h.backend.Audit(c, r.guest, "backup_restored_failed", map[string]any{
			"vmid": r.guest.Vmid, "via": "portal", "outcome": "refused",
			"backup_time": r.backup.Time.UTC().Format(time.RFC3339), "proxmox": portalTruncate(err.Error(), 300),
		})
		code := portal.CodeUnavailableNow
		if strings.Contains(strings.ToLower(err.Error()), "is locked") {
			code = portal.CodeMachineBusy
		}
		return portalRestoreRefusal(code)
	}
	if err := h.store.Running(wctx, id, upid); err != nil {
		// The task runs; the row stays dispatching and, with no task on it, the engine fails it as
		// unknown (a restore that ends later takes today's path: the record goes to review).
		slog.Error("portal restore: recording the task failed", "machine_id", r.a.MachineID, "error", err)
		return c.Status(fiber.StatusAccepted).JSON(h.accepted(id, "dispatching", r.backup.Time))
	}
	return c.Status(fiber.StatusAccepted).JSON(h.accepted(id, "running", r.backup.Time))
}

func (h *PortalRestoreHandler) accepted(id uuid.UUID, state string, backupTime time.Time) fiber.Map {
	return fiber.Map{"restore": fiber.Map{"id": id, "state": state, "backup_time": backupTime.UTC().Format(time.RFC3339)}}
}

// lastLook is plan §8.3 step 6: the record is still attached, not suspended and not in review; the
// guest's configuration digest is the one before holds; it is still stopped. A change aborts with
// machine_busy.
func (h *PortalRestoreHandler) lastLook(r *restoreRun, before portalrestore.Before) (code portal.Code, reason string) {
	c, ctx := r.c, r.c.Context()
	a, err := h.store.Reload(ctx, r.userID, r.a.MachineID)
	switch {
	case err != nil:
		slog.Warn("portal restore: the last look could not read the record", "machine_id", r.a.MachineID, "error", err)
		return portal.CodeMachineBusy, reasonLastLook
	case a.Suspended || a.State != portal.Available:
		return portal.CodeMachineBusy, reasonLastLook
	}
	if flagged, ferr := h.store.NeedsProvider(ctx, r.a.MachineID); ferr != nil {
		return portal.CodeMachineBusy, reasonLastLook
	} else if flagged {
		return portal.CodeNeedsProvider, reasonNeedsAttention
	}
	cfg, err := h.backend.Config(c, r.guest)
	if err != nil || before.Digest == "" || portalConfigDigest(cfg) != before.Digest {
		return portal.CodeMachineBusy, reasonLastLook
	}
	status, err := h.backend.Status(c, r.guest)
	if err != nil || status != "stopped" {
		return portal.CodeMachineBusy, reasonLastLook
	}
	return "", ""
}
