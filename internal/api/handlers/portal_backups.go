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
	"github.com/bigjakk/nexara/internal/portalbackup"
)

// portalBackupStore is what the listing reads. *db.Queries satisfies it.
type portalBackupStore interface {
	backuparchive.CandidateQueries
	GetPortalMachineBackupScope(ctx context.Context, machineID uuid.UUID) (db.GetPortalMachineBackupScopeRow, error)
	ListChosenPortalBackupStorages(ctx context.Context, clusterID uuid.UUID) ([]string, error)
	GetNode(ctx context.Context, id uuid.UUID) (db.Node, error)
	// CountPortalRestoresToday is the restores of the machine that reached running in the last day.
	CountPortalRestoresToday(ctx context.Context, machineID uuid.UUID) (int32, error)
}

// PortalBackupHandler serves a machine's own backups (PORTAL-BACKUP-RESTORE-PLAN.md §7, §8.1). eng
// supplies the origin of each backup and the summary of the machine's own; without one (no Proxmox
// client cache) the list is the restore's alone.
type PortalBackupHandler struct {
	q   portalBackupMadeStore
	eng portalBackupEngine
}

// NewPortalBackupHandler creates the handler over the database.
func NewPortalBackupHandler(queries *db.Queries, eng *portalbackup.Engine) *PortalBackupHandler {
	h := &PortalBackupHandler{q: queries}
	if eng != nil { // a nil *Engine in the interface would not compare equal to nil
		h.eng = eng
	}
	return h
}

// portalBackup is all a portal user learns of a backup: an opaque id, when it was taken, how big
// it is and whether it can be restored. Nothing of where it lives.
type portalBackup struct {
	ID     uuid.UUID `json:"id"`
	Time   string    `json:"time"`
	Size   int64     `json:"size"`
	Status string    `json:"status"`
	// Origin is who made it: you, member, schedule or provider (a backup made in the portal is marked
	// only while a record of it, verified, holds).
	Origin string `json:"origin,omitempty"`
}

// portalBackupSet is the machine's backups as the listing and a restore both see them: the same
// candidates, the same eligibility, so a restore resolves an id to exactly what the listing showed.
type portalBackupSet struct {
	Scope db.GetPortalMachineBackupScopeRow
	Node  db.Node // the guest's node
	Res   portal.EligibleResult
	Facts map[portal.BackupKey]*db.BackupFact
	Empty bool // nothing is offered: not a VM, or no storage is chosen
}

// loadPortalBackups reads the machine's candidates and joins them with their facts. The errors it
// returns are final answers (a refusal, or the fixed 503).
func loadPortalBackups(ctx context.Context, q portalBackupStore, machineID uuid.UUID, guest db.Vm) (portalBackupSet, error) {
	scope, err := q.GetPortalMachineBackupScope(ctx, machineID)
	if errors.Is(err, pgx.ErrNoRows) {
		return portalBackupSet{}, portalRefusal(portal.ErrUnavailable)
	}
	if err != nil {
		return portalBackupSet{}, portalBackupUnavailable("reading the record", err)
	}
	set := portalBackupSet{Scope: scope, Empty: true}
	if scope.GuestType != portal.GuestQemu {
		return set, nil
	}
	chosen, err := q.ListChosenPortalBackupStorages(ctx, scope.ClusterID)
	if err != nil {
		return set, portalBackupUnavailable("reading the chosen storages", err)
	}
	if len(chosen) == 0 {
		return set, nil
	}
	set.Empty = false
	if set.Node, err = q.GetNode(ctx, guest.NodeID); err != nil {
		return set, portalBackupUnavailable("reading the guest's node", err)
	}
	cands, err := backuparchive.Candidates(ctx, q, scope.ClusterID, []backuparchive.Scope{{VMID: scope.Vmid, TenureStarted: scope.TenureStartedAt}}, chosen)
	if err != nil {
		return set, portalBackupUnavailable("reading the candidates", err)
	}
	in := portal.EligibleInput{PVEUID: scope.PveUid, TenureStarted: scope.TenureStartedAt, MovedAt: scope.MovedAt.Time, MachineNode: set.Node.Name,
		ChosenStorages: make(map[string]bool, len(chosen))}
	for _, s := range chosen {
		in.ChosenStorages[s] = true
	}
	set.Facts = make(map[portal.BackupKey]*db.BackupFact, len(cands))
	for _, cand := range cands {
		in.Candidates = append(in.Candidates, cand.BackupCandidate)
		if cand.Fact != nil {
			set.Facts[cand.Key] = cand.Fact
		}
	}
	set.Res = portal.EligibleBackups(in)
	return set, nil
}

// List handles GET /api/v1/portal/machines/:machine_id/backups. It makes no Proxmox call: it joins
// the inventories the collector keeps with the facts it read, then applies portal.EligibleBackups.
func (h *PortalBackupHandler) List(c fiber.Ctx, _ *apischema.Params) error {
	a, guest, err := portalGuestFor(c, portal.BackupRead)
	if err != nil {
		return err
	}
	ctx := c.Context()
	today, err := h.q.CountPortalRestoresToday(ctx, a.MachineID)
	if err != nil {
		return portalBackupUnavailable("counting the day's restores", err)
	}
	answer := fiber.Map{
		"backups": []portalBackup{}, "checking_count": 0,
		"restores_left_today": max(0, a.RestoreLimit-int(today)), "restore": portal.RestoreViewOf(a),
	}
	set, err := loadPortalBackups(ctx, h.q, a.MachineID, guest)
	if err != nil {
		return err
	}
	if h.eng != nil {
		own, oerr := ownBackups(ctx, h.eng, h.q, a, set)
		if oerr != nil {
			return portalBackupUnavailable("reading the machine's own backups", oerr)
		}
		answer["own_backups"] = own
	}
	if set.Empty {
		return c.JSON(answer)
	}
	if set.Res.NoIdentity { // nothing to match a backup against: the provider restores it
		answer["unavailable"] = "ask_provider"
		return c.JSON(answer)
	}
	var marks map[portalbackup.MarkKey]portalbackup.Mark
	if h.eng != nil {
		keys := make([]portalbackup.MarkKey, 0, len(set.Res.Backups))
		for _, b := range set.Res.Backups {
			keys = append(keys, portalBackupMarkKey(set.Facts[b.Key]))
		}
		userID, _ := c.Locals("user_id").(uuid.UUID)
		if marks, err = h.eng.Marks(ctx, a.MachineID, userID, keys); err != nil {
			return portalBackupUnavailable("reading the backups' origins", err)
		}
	}
	out := make([]portalBackup, 0, len(set.Res.Backups))
	for _, b := range set.Res.Backups {
		pb := portalBackup{ID: set.Facts[b.Key].ID, Time: b.Time.UTC().Format(time.RFC3339), Size: b.Size, Status: string(b.Status)}
		if m, ok := marks[portalBackupMarkKey(set.Facts[b.Key])]; ok {
			pb.Origin = m.Origin
			if m.Deleting {
				pb.Status = "deleting"
			}
		}
		out = append(out, pb)
	}
	answer["backups"], answer["checking_count"] = out, set.Res.CheckingCount
	return c.JSON(answer)
}

func portalBackupUnavailable(what string, err error) error {
	slog.Error("portal backups: "+what+" failed", "error", err)
	return fiber.NewError(fiber.StatusServiceUnavailable, "Portal check failed")
}
