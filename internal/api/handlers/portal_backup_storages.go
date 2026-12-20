package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
)

// portalBackupStorageRead is the choices read, shared by the handler and its transaction.
type portalBackupStorageRead interface {
	ListPortalBackupStorageChoices(ctx context.Context, clusterID uuid.UUID) ([]db.ListPortalBackupStorageChoicesRow, error)
}

// portalBackupStorageTx is what a change of the set does inside its one transaction.
type portalBackupStorageTx interface {
	portalBackupStorageRead
	GetPortalBackupTarget(ctx context.Context, clusterID uuid.UUID) (string, error)
	ClearPortalBackupTarget(ctx context.Context, clusterID uuid.UUID) error
	SetPortalBackupTarget(ctx context.Context, arg db.SetPortalBackupTargetParams) error
	LockPortalBackupStorages(ctx context.Context, clusterID string) error
	DeletePortalBackupStoragesNotIn(ctx context.Context, arg db.DeletePortalBackupStoragesNotInParams) ([]string, error)
	InsertPortalBackupStorages(ctx context.Context, arg db.InsertPortalBackupStoragesParams) ([]string, error)
}

// PortalBackupStorageHandler is the staff choice of the backup storages a cluster's handed-over
// machines may restore from (PORTAL-BACKUP-RESTORE-PLAN.md §5, §7).
type PortalBackupStorageHandler struct {
	q      portalBackupStorageRead
	begin  func(ctx context.Context, fn func(portalBackupStorageTx) error) error
	record func(c fiber.Ctx, clusterID uuid.UUID, details json.RawMessage)
}

// NewPortalBackupStorageHandler creates the handler.
func NewPortalBackupStorageHandler(pool *pgxpool.Pool, queries *db.Queries, eventPub *events.Publisher) *PortalBackupStorageHandler {
	h := &PortalBackupStorageHandler{q: queries}
	h.record = func(c fiber.Ctx, clusterID uuid.UUID, details json.RawMessage) {
		AuditLog(c, queries, eventPub, ClusterUUID(clusterID), "portal_backup_storages", clusterID.String(),
			"portal_backup_storages_update", details)
	}
	h.begin = func(ctx context.Context, fn func(portalBackupStorageTx) error) (err error) {
		tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
		if err != nil {
			return fmt.Errorf("begin backup storage change: %w", err)
		}
		defer func() {
			rbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			if rbErr := tx.Rollback(rbCtx); rbErr != nil && !errors.Is(rbErr, pgx.ErrTxClosed) {
				slog.Warn("portal backup storages: rollback failed", "error", rbErr)
			}
		}()
		if err := fn(queries.WithTx(tx)); err != nil {
			return err
		}
		if err := tx.Commit(ctx); err != nil {
			return fmt.Errorf("commit backup storage change: %w", err)
		}
		return nil
	}
	return h
}

type portalBackupStorageJSON struct {
	Storage string `json:"storage"`
	Type    string `json:"type"`
	Shared  bool   `json:"shared"`
	Chosen  bool   `json:"chosen"`
	// Target is the storage customer-made backups go to: at most one per cluster, and a chosen one.
	Target bool `json:"target"`
	// Missing: chosen, but no longer a backup storage of the cluster; staff can untick it.
	Missing bool `json:"missing"`
}

func portalBackupStorageItems(rows []db.ListPortalBackupStorageChoicesRow) []portalBackupStorageJSON {
	out := make([]portalBackupStorageJSON, 0, len(rows))
	for _, r := range rows {
		out = append(out, portalBackupStorageJSON{Storage: r.Storage, Type: r.Type, Shared: r.Shared, Chosen: r.Chosen, Target: r.Target, Missing: r.Missing})
	}
	return out
}

// List handles GET …/portal/backup-storages.
func (h *PortalBackupStorageHandler) List(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	rows, err := h.q.ListPortalBackupStorageChoices(c.Context(), clusterID)
	if err != nil {
		return fmt.Errorf("list backup storages: %w", err)
	}
	return RespondItems(c, portalBackupStorageItems(rows))
}

// errPortalBackupTargetMissing refuses a chosen storage that left the cluster as a new target: Back up now
// would be offered on it, then refused. Kept as the target, it is left alone.
var errPortalBackupTargetMissing = errors.New("portal: the target is no longer a backup storage of this cluster")

// errPortalBackupStorageUnknown carries the requested names that are not a backup storage of the cluster.
type errPortalBackupStorageUnknown struct{ names []string }

func (e *errPortalBackupStorageUnknown) Error() string {
	return "portal: not a backup storage of this cluster: " + strings.Join(e.names, ", ")
}

// Put handles PUT …/portal/backup-storages: the set becomes exactly the names sent, in one
// transaction. A name that is not a backup-capable storage of the cluster refuses the whole request.
func (h *PortalBackupStorageHandler) Put(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	caller, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return fiber.NewError(fiber.StatusUnauthorized, "Authentication required")
	}
	want := slices.Compact(slices.Sorted(slices.Values(p.Strings("storages"))))
	if want == nil {
		want = []string{} // a nil array is SQL NULL: "keep none" would delete nothing
	}
	// target: "" clears it, a name sets it (it must be one of the storages sent), an absent key keeps it.
	target, targetSent := p.OptString("target")
	target = strings.TrimSpace(target)
	if targetSent && target != "" && !slices.Contains(want, target) {
		return portalFail(c, fiber.StatusUnprocessableEntity, "invalid_target",
			"The target is not one of the chosen storages: "+target, nil)
	}
	var added, removed []string
	var oldTarget, newTarget string
	var rows []db.ListPortalBackupStorageChoicesRow
	err = h.begin(c.Context(), func(tx portalBackupStorageTx) error {
		ctx := c.Context()
		if err := tx.LockPortalBackupStorages(ctx, clusterID.String()); err != nil {
			return fmt.Errorf("lock backup storages: %w", err)
		}
		choices, err := tx.ListPortalBackupStorageChoices(ctx, clusterID)
		if err != nil {
			return fmt.Errorf("list backup storages: %w", err)
		}
		var unknown []string
		for _, name := range want {
			if !slices.ContainsFunc(choices, func(r db.ListPortalBackupStorageChoicesRow) bool { return r.Storage == name }) {
				unknown = append(unknown, name)
			}
		}
		if len(unknown) > 0 {
			return &errPortalBackupStorageUnknown{names: unknown}
		}
		if removed, err = tx.DeletePortalBackupStoragesNotIn(ctx, db.DeletePortalBackupStoragesNotInParams{ClusterID: clusterID, Keep: want}); err != nil {
			return fmt.Errorf("drop backup storages: %w", err)
		}
		if oldTarget, err = tx.GetPortalBackupTarget(ctx, clusterID); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("read the target: %w", err)
		}
		newTarget = oldTarget
		if targetSent {
			newTarget = target
		}
		if !slices.Contains(want, newTarget) { // a kept target that left the set goes with it
			newTarget = ""
		}
		if newTarget != "" && newTarget != oldTarget && slices.ContainsFunc(choices, func(r db.ListPortalBackupStorageChoicesRow) bool {
			return r.Storage == newTarget && r.Missing
		}) {
			return errPortalBackupTargetMissing
		}
		if added, err = tx.InsertPortalBackupStorages(ctx, db.InsertPortalBackupStoragesParams{ClusterID: clusterID, CreatedBy: caller, Storages: want}); err != nil {
			return fmt.Errorf("add backup storages: %w", err)
		}
		if newTarget != oldTarget {
			if err := tx.ClearPortalBackupTarget(ctx, clusterID); err != nil {
				return fmt.Errorf("clear the target: %w", err)
			}
		}
		if newTarget != "" && newTarget != oldTarget {
			if err := tx.SetPortalBackupTarget(ctx, db.SetPortalBackupTargetParams{ClusterID: clusterID, Target: newTarget}); err != nil {
				return fmt.Errorf("set the target: %w", err)
			}
		}
		if rows, err = tx.ListPortalBackupStorageChoices(ctx, clusterID); err != nil {
			return fmt.Errorf("list backup storages: %w", err)
		}
		return nil
	})
	var unknown *errPortalBackupStorageUnknown
	if errors.As(err, &unknown) {
		return portalFail(c, fiber.StatusUnprocessableEntity, "invalid_storages",
			"Not a backup storage of this cluster: "+strings.Join(unknown.names, ", "), nil)
	}
	if errors.Is(err, errPortalBackupTargetMissing) {
		return portalFail(c, fiber.StatusUnprocessableEntity, "invalid_target",
			"The target is no longer a backup storage of this cluster: "+target, nil)
	}
	if err != nil {
		return err
	}
	if len(added)+len(removed) > 0 || newTarget != oldTarget {
		slices.Sort(added)
		slices.Sort(removed)
		raw, mErr := json.Marshal(map[string]any{"added": nonNil(added), "removed": nonNil(removed), "target": newTarget})
		if mErr == nil {
			h.record(c, clusterID, raw)
		}
	}
	return RespondItems(c, portalBackupStorageItems(rows))
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
