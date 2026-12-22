// Package portalbackup is the portal's customer-made backups (PORTAL-BACKUP-RESTORE-PLAN.md §19): Back
// up now and the schedule's runs (Start), the delete of a backup made in the portal and the rotation of
// the oldest ones (Delete), and the leader-only loops that settle what the portal started (RunReconcile)
// and start what is due (RunSchedules).
//
// A backup is the portal's only through its portal_backups row: present, of the machine's current
// tenure, and its facts row read ok with the record's uid. Anything ambiguous resolves to "not
// portal-made": never matched, never counted, never deleted. Proxmox never prunes (every call sends
// keep-all), so rotation is the only thing that removes a backup, and it removes only those.
package portalbackup

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/bigjakk/nexara/internal/audit"
	"github.com/bigjakk/nexara/internal/backuparchive"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/portal"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// The portal_backups states, as migration 000185 spells them.
const (
	stateStarting = "starting"
	stateRunning  = "running"
	statePresent  = "present"
	stateFailed   = "failed"
	stateDeleting = "deleting"
	stateDeleted  = "deleted"
)

// The staff-only reasons a row failed or went away (portal_backups.failure).
const (
	failTask         = "task_failed"
	failDispatchLost = "dispatch_lost"
	failNotFound     = "not_found"
	failAmbiguous    = "ambiguous"
	failGone         = "gone"     // found in neither inventory, not deleted by the portal
	failTooLong      = "too_long" // a container's, stopped by the engine (stopOverrun)
)

// The limits of the design (PLAN-P4 Decisions 5, 7, 9, 10, 11).
const (
	// ManualPerDay is how many times a machine may Back up now in 24 hours.
	ManualPerDay = 3

	// startingLostAfter: a claim with no task this old is a call that was lost.
	startingLostAfter = 10 * time.Minute
	// noTaskAfter: a running (or deleting) row whose task_history row never appeared.
	noTaskAfter = 2 * time.Hour
	// matchSkewBefore and matchSkewAfter bracket a finished backup's time around its task.
	matchSkewBefore = 60 * time.Second
	matchSkewAfter  = 10 * time.Minute
	// notFoundAfter: a finished task whose backup the inventory still does not list.
	notFoundAfter = 2 * time.Hour
	// goneAfter: a present row unchanged this long whose backup neither inventory lists has gone.
	goneAfter = 10 * time.Minute
	// deleteStaleAfter: a deleting row with no task this old goes back to present.
	deleteStaleAfter = 10 * time.Minute
	// rotationGiveUp bounds how long a rotation that cannot finish is retried.
	rotationGiveUp = time.Hour
	// rotationEvery spaces one row's rotation attempts.
	rotationEvery = time.Minute
	// missedAfter: a scheduled run later than this is skipped, not run.
	missedAfter = 6 * time.Hour
	// dailyGap and weeklyGap are the least time between two scheduled runs: a schedule moved forward after
	// each run cannot make more of them than its name says.
	dailyGap  = 20 * time.Hour
	weeklyGap = 156 * time.Hour

	// callTimeout bounds one Proxmox call.
	callTimeout = 30 * time.Second
	// rowBudget bounds one row's whole pass.
	rowBudget = 3 * time.Minute
)

// Queries is the engine's slice of the database. *db.Queries satisfies it.
type Queries interface {
	backuparchive.CandidateQueries

	LockPortalMachineForBackup(ctx context.Context, machineID uuid.UUID) (db.LockPortalMachineForBackupRow, error)
	HasPendingPortalMove(ctx context.Context, machineID uuid.UUID) (bool, error)
	GetPortalMachineBackupState(ctx context.Context, machineID uuid.UUID) (db.GetPortalMachineBackupStateRow, error)
	LockPortalBackupCluster(ctx context.Context, clusterID string) error
	GetPortalBackupTarget(ctx context.Context, clusterID uuid.UUID) (string, error)
	CountOpenPortalRestoresOfMachine(ctx context.Context, machineID uuid.UUID) (int64, error)
	GetLastScheduledPortalBackupDue(ctx context.Context, machineID uuid.UUID) (time.Time, error)
	CountOpenPortalBackupsOfMachine(ctx context.Context, machineID uuid.UUID) (int64, error)
	CountManualPortalBackupsSince(ctx context.Context, arg db.CountManualPortalBackupsSinceParams) (int64, error)
	CountOpenPortalBackupsOfCluster(ctx context.Context, clusterID uuid.UUID) (int64, error)
	CountOpenContainerBackupsOfOwner(ctx context.Context, arg db.CountOpenContainerBackupsOfOwnerParams) (int64, error)
	InsertPortalBackupClaim(ctx context.Context, arg db.InsertPortalBackupClaimParams) (db.PortalBackup, error)
	DeletePortalBackupClaim(ctx context.Context, id uuid.UUID) (int64, error)
	SetPortalBackupRunning(ctx context.Context, arg db.SetPortalBackupRunningParams) (uuid.UUID, error)
	GetStoragePoolOnNode(ctx context.Context, arg db.GetStoragePoolOnNodeParams) (db.StoragePool, error)

	ListOpenPortalBackups(ctx context.Context) ([]db.ListOpenPortalBackupsRow, error)
	FailPortalBackup(ctx context.Context, arg db.FailPortalBackupParams) (uuid.UUID, error)
	MarkPortalBackupPresent(ctx context.Context, arg db.MarkPortalBackupPresentParams) (uuid.UUID, error)
	ListPortalBackupVolumesInUse(ctx context.Context, arg db.ListPortalBackupVolumesInUseParams) ([]db.ListPortalBackupVolumesInUseRow, error)
	ListPortalBackupsOfMachine(ctx context.Context, arg db.ListPortalBackupsOfMachineParams) ([]db.ListPortalBackupsOfMachineRow, error)
	ListUnrotatedPortalBackups(ctx context.Context) ([]db.ListUnrotatedPortalBackupsRow, error)
	SetPortalBackupRotated(ctx context.Context, id uuid.UUID) (int64, error)
	SetMachinePortalBackupsRotated(ctx context.Context, machineID uuid.UUID) (int64, error)
	ListPortalBackupNotedVolumes(ctx context.Context, arg db.ListPortalBackupNotedVolumesParams) ([]db.ListPortalBackupNotedVolumesRow, error)
	CountDeletingPortalBackupsOfMachine(ctx context.Context, machineID uuid.UUID) (int64, error)
	GetPortalBackupForDelete(ctx context.Context, arg db.GetPortalBackupForDeleteParams) (db.GetPortalBackupForDeleteRow, error)
	ClaimPortalBackupDelete(ctx context.Context, arg db.ClaimPortalBackupDeleteParams) (uuid.UUID, error)
	RevertPortalBackupDelete(ctx context.Context, id uuid.UUID) (int64, error)
	SetPortalBackupDeleteUPID(ctx context.Context, arg db.SetPortalBackupDeleteUPIDParams) (int64, error)
	SettlePortalBackupDeleted(ctx context.Context, arg db.SettlePortalBackupDeletedParams) (int64, error)
	FindPortalBackupByVolume(ctx context.Context, arg db.FindPortalBackupByVolumeParams) (db.FindPortalBackupByVolumeRow, error)
	ListGonePortalBackups(ctx context.Context, before time.Time) ([]uuid.UUID, error)
	MarkPortalBackupGone(ctx context.Context, id uuid.UUID) (int64, error)
	ListDuePortalBackupMachines(ctx context.Context, now time.Time) ([]db.ListDuePortalBackupMachinesRow, error)
	AdvancePortalBackupNext(ctx context.Context, arg db.AdvancePortalBackupNextParams) (int64, error)
	GetOpenPortalBackupOfMachine(ctx context.Context, machineID uuid.UUID) (db.GetOpenPortalBackupOfMachineRow, error)
	GetNewestPortalBackupOfMachine(ctx context.Context, machineID uuid.UUID) (db.GetNewestPortalBackupOfMachineRow, error)

	GetVMByClusterAndVmid(ctx context.Context, arg db.GetVMByClusterAndVmidParams) (db.Vm, error)
	GetNode(ctx context.Context, id uuid.UUID) (db.Node, error)
	ListNodesByCluster(ctx context.Context, clusterID uuid.UUID) ([]db.Node, error)
	ListStoragePoolsByCluster(ctx context.Context, clusterID uuid.UUID) ([]db.StoragePool, error)
	GetTaskByUpid(ctx context.Context, upid string) (db.TaskHistory, error)
	InsertTaskHistory(ctx context.Context, arg db.InsertTaskHistoryParams) (db.TaskHistory, error)
	InsertAuditLog(ctx context.Context, arg db.InsertAuditLogParams) error
}

// Client is what the engine uses of the Proxmox client.
type Client interface {
	TriggerBackup(ctx context.Context, node string, params proxmox.BackupParams) (string, error)
	GetStorageVolume(ctx context.Context, node, storage, volume string) (proxmox.StorageVolume, error)
	DeleteStorageContent(ctx context.Context, node, storage, volume string) (string, error)
	GetGuestState(ctx context.Context, node string, container bool, vmid int) (proxmox.GuestState, error)
	GetCTSnapshotFeature(ctx context.Context, node string, vmid int) (bool, error)
	GetCTConfig(ctx context.Context, node string, vmid int) (proxmox.VMConfig, error)
	GetTaskLog(ctx context.Context, node, upid string, start int) ([]proxmox.TaskLogEntry, error)
	StopNodeTask(ctx context.Context, node, upid string) error
}

// ClientFor builds the cluster's client.
type ClientFor func(ctx context.Context, clusterID uuid.UUID) (Client, error)

// Settings are the install-wide limits (the portal defaults).
type Settings interface {
	// BackupLimits is the open backups a cluster may have at once, and the free space the target
	// storage must keep, in percent.
	BackupLimits(ctx context.Context) (concurrency, minFreePct int, err error)
}

// Tx runs fn in one transaction, with a Queries bound to it: committed when fn returns nil, rolled
// back otherwise.
type Tx interface {
	Do(ctx context.Context, fn func(Queries) error) error
}

// PoolTx runs the transactions on the database pool.
func PoolTx(pool *pgxpool.Pool, q *db.Queries) Tx { return poolTx{pool: pool, q: q} }

type poolTx struct {
	pool *pgxpool.Pool
	q    *db.Queries
}

func (p poolTx) Do(ctx context.Context, fn func(Queries) error) (err error) {
	tx, err := p.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return fmt.Errorf("begin portal backup transaction: %w", err)
	}
	defer func() {
		rbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if rbErr := tx.Rollback(rbCtx); rbErr != nil && rbErr != pgx.ErrTxClosed {
			slog.Warn("portal backups: rollback failed", "error", rbErr)
		}
	}()
	if err := fn(p.q.WithTx(tx)); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit portal backup transaction: %w", err)
	}
	return nil
}

// Actor is who asked: a person, or the system (a scheduled run, rotation).
type Actor struct {
	UserID uuid.UUID
	System bool
}

// The customer refusal codes (PLAN-P4 Decision 13) and the engine's own.
const (
	CodeBackupsOff         = "backups_off"
	CodeBackupRunning      = "backup_running"
	CodeRestoreRunning     = "restore_running"
	CodeMachineBusy        = "machine_busy"
	CodeUnavailableNow     = "backups_unavailable_now"
	CodeTooManyBackups     = "too_many_backups"
	CodeBackupsBusy        = "backups_busy"
	CodeBackupNotFound     = "backup_not_found"
	CodeNotPortalBackup    = "not_portal_backup"
	CodeBackupProtected    = "backup_protected"
	CodeBackupDeleting     = "backup_deleting"
	CodeStopFirst          = "stop_first"
	CodeStoppedBackup      = "stopped_backup" // asks first: started before its backup has run, the machine is shut down for it
	CodeNoLiveBackups      = "no_live_backups"
	CodeCheckFailed        = "check_failed"
	CodeNeedsProvider      = "needs_provider" // a failed restore left the machine waiting for staff
	CodeSlotGone           = "slot_gone"      // a scheduled slot another pass took: never shown to anyone
	refusalReasonProxmox   = "proxmox_refused"
	refusalReasonNotOnNode = "guest_not_on_node"
)

// Refusal is a request the engine will not carry out. Status and Code are what the caller answers;
// Reason is the precise cause, for the staff audit row only (never in an answer). Audited is set when
// the caller has nothing to audit: the engine already wrote the row, or only asks (CodeStoppedBackup).
type Refusal struct {
	Status  int
	Code    string
	Reason  string
	Audited bool
}

func (r *Refusal) Error() string { return "portal backup refused: " + r.Code + " (" + r.Reason + ")" }

var refusalStatus = map[string]int{
	CodeBackupsOff: http.StatusConflict, CodeBackupRunning: http.StatusConflict, CodeRestoreRunning: http.StatusConflict,
	CodeMachineBusy: http.StatusConflict, CodeUnavailableNow: http.StatusConflict, CodeTooManyBackups: http.StatusTooManyRequests,
	CodeBackupsBusy: http.StatusTooManyRequests, CodeBackupNotFound: http.StatusNotFound, CodeNotPortalBackup: http.StatusConflict,
	CodeBackupProtected: http.StatusConflict, CodeBackupDeleting: http.StatusConflict, CodeCheckFailed: http.StatusServiceUnavailable,
	CodeSlotGone: http.StatusConflict, CodeNeedsProvider: http.StatusConflict,
	CodeStopFirst: http.StatusConflict, CodeNoLiveBackups: http.StatusConflict, CodeStoppedBackup: http.StatusConflict,
}

func refuse(code, reason string) *Refusal {
	return &Refusal{Status: refusalStatus[code], Code: code, Reason: reason}
}

// Engine starts, deletes and settles the portal's backups. Its passes are idempotent: every step is a
// compare-and-set on a row's state or a read before the write, so replicas, restarts and repeated
// passes repeat nothing.
type Engine struct {
	q        Queries
	tx       Tx
	settings Settings
	client   ClientFor
	pub      audit.Publisher
	logger   *slog.Logger
	now      func() time.Time

	mu       sync.Mutex
	notBef   map[uuid.UUID]time.Time    // the earliest next rotation attempt of a row
	runs     map[uuid.UUID]containerRun // the containers' backups that have begun, by row
	refusals map[uuid.UUID]string       // why a machine's due run could not start last time
}

// New creates the engine. pub may be nil.
func New(q Queries, tx Tx, settings Settings, client ClientFor, pub audit.Publisher, logger *slog.Logger) *Engine {
	if logger == nil {
		logger = slog.Default()
	}
	return &Engine{q: q, tx: tx, settings: settings, client: client, pub: pub, logger: logger, now: time.Now,
		notBef: map[uuid.UUID]time.Time{}, runs: map[uuid.UUID]containerRun{}, refusals: map[uuid.UUID]string{}}
}

// hold spaces the next rotation attempt of a row.
func (e *Engine) hold(id uuid.UUID) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.notBef[id] = e.now().Add(rotationEvery)
}

func (e *Engine) waiting(id uuid.UUID) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.now().Before(e.notBef[id])
}

func (e *Engine) forget(id uuid.UUID) {
	e.mu.Lock()
	defer e.mu.Unlock()
	delete(e.notBef, id)
}

// NewSettings reads the engine's limits from the portal's defaults on every call, so a change in the
// admin page takes effect on the next claim.
func NewSettings(q portal.SettingsQuerier) Settings { return portalSettings{q: q} }

type portalSettings struct{ q portal.SettingsQuerier }

func (s portalSettings) BackupLimits(ctx context.Context) (concurrency, minFreePct int, err error) {
	d, err := portal.LoadDefaults(ctx, s.q)
	if err != nil {
		return 0, 0, fmt.Errorf("load the portal defaults: %w", err)
	}
	return d.BackupConcurrency, d.MinFreePct, nil
}
