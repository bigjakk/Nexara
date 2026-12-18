package handlers

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/backuparchive"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/portal"
)

// portalBackupStore is what the listing reads. *db.Queries satisfies it.
type portalBackupStore interface {
	backuparchive.CandidateQueries
	GetPortalMachineBackupScope(ctx context.Context, machineID uuid.UUID) (db.GetPortalMachineBackupScopeRow, error)
	ListChosenPortalBackupStorages(ctx context.Context, clusterID uuid.UUID) ([]string, error)
	GetNode(ctx context.Context, id uuid.UUID) (db.Node, error)
}

// PortalBackupHandler serves a machine's own backups (PORTAL-BACKUP-RESTORE-PLAN.md §7, §8.1).
type PortalBackupHandler struct{ q portalBackupStore }

// NewPortalBackupHandler creates the handler over the database.
func NewPortalBackupHandler(queries *db.Queries) *PortalBackupHandler {
	return &PortalBackupHandler{q: queries}
}

// portalBackup is all a portal user learns of a backup: an opaque id, when it was taken, how big
// it is and whether it can be restored. Nothing of where it lives.
type portalBackup struct {
	ID     uuid.UUID `json:"id"`
	Time   string    `json:"time"`
	Size   int64     `json:"size"`
	Status string    `json:"status"`
}

// List handles GET /api/v1/portal/machines/:machine_id/backups. It makes no Proxmox call: it joins
// the inventories the collector keeps with the facts it read, then applies portal.EligibleBackups.
func (h *PortalBackupHandler) List(c fiber.Ctx, _ *apischema.Params) error {
	_, guest, err := portalGuestFor(c, portal.BackupRead)
	if err != nil {
		return err
	}
	a, _ := c.Locals(LocalsPortalAccess).(portal.Access)
	ctx := c.Context()
	scope, err := h.q.GetPortalMachineBackupScope(ctx, a.MachineID)
	if errors.Is(err, pgx.ErrNoRows) {
		return portalRefusal(portal.ErrUnavailable)
	}
	if err != nil {
		return portalBackupUnavailable("reading the record", err)
	}
	empty := fiber.Map{"backups": []portalBackup{}, "checking_count": 0}
	if scope.GuestType != portal.GuestQemu {
		return c.JSON(empty)
	}
	chosen, err := h.q.ListChosenPortalBackupStorages(ctx, scope.ClusterID)
	if err != nil {
		return portalBackupUnavailable("reading the chosen storages", err)
	}
	if len(chosen) == 0 {
		return c.JSON(empty)
	}
	node, err := h.q.GetNode(ctx, guest.NodeID)
	if err != nil {
		return portalBackupUnavailable("reading the guest's node", err)
	}
	cands, err := backuparchive.Candidates(ctx, h.q, scope.ClusterID, []backuparchive.Scope{{VMID: scope.Vmid, TenureStarted: scope.TenureStartedAt}}, chosen)
	if err != nil {
		return portalBackupUnavailable("reading the candidates", err)
	}

	in := portal.EligibleInput{PVEUID: scope.PveUid, TenureStarted: scope.TenureStartedAt, MachineNode: node.Name,
		ChosenStorages: make(map[string]bool, len(chosen))}
	for _, s := range chosen {
		in.ChosenStorages[s] = true
	}
	ids := make(map[portal.BackupKey]uuid.UUID, len(cands))
	for _, cand := range cands {
		in.Candidates = append(in.Candidates, cand.BackupCandidate)
		if cand.Fact != nil {
			ids[cand.Key] = cand.Fact.ID
		}
	}
	res := portal.EligibleBackups(in)
	if res.NoIdentity { // nothing to match a backup against: the provider restores it
		return c.JSON(fiber.Map{"backups": []portalBackup{}, "checking_count": 0, "unavailable": "ask_provider"})
	}
	out := make([]portalBackup, 0, len(res.Backups))
	for _, b := range res.Backups {
		out = append(out, portalBackup{ID: ids[b.Key], Time: b.Time.UTC().Format(time.RFC3339), Size: b.Size, Status: string(b.Status)})
	}
	return c.JSON(fiber.Map{"backups": out, "checking_count": res.CheckingCount})
}

func portalBackupUnavailable(what string, err error) error {
	slog.Error("portal backups: "+what+" failed", "error", err)
	return fiber.NewError(fiber.StatusServiceUnavailable, "Portal check failed")
}
