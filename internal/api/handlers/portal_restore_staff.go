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
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/portal"
	"github.com/bigjakk/nexara/internal/portalrestore"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// portalRestoreResolveStore is the database side of Resolve.
type portalRestoreResolveStore interface {
	GetActivePortalMachineByGuest(ctx context.Context, arg db.GetActivePortalMachineByGuestParams) (db.PortalMachine, error)
	GetPortalRestoreForResolve(ctx context.Context, arg db.GetPortalRestoreForResolveParams) (db.GetPortalRestoreForResolveRow, error)
	ResolvePortalRestore(ctx context.Context, arg db.ResolvePortalRestoreParams) (uuid.UUID, error)
	GetVMByClusterAndVmid(ctx context.Context, arg db.GetVMByClusterAndVmidParams) (db.Vm, error)
	ListRunningTaskHistoryByCluster(ctx context.Context, clusterID uuid.UUID) ([]db.TaskHistory, error)
	HasPendingPortalMove(ctx context.Context, machineID uuid.UUID) (bool, error)
}

// portalResolveClient is what Resolve uses of the Proxmox client.
type portalResolveClient interface {
	portalrestore.FirewallClient
	GetCTConfig(ctx context.Context, node string, vmid int) (proxmox.VMConfig, error)
	GetGuestPending(ctx context.Context, node, kind string, vmid int) ([]proxmox.GuestPendingEntry, error)
}

// portalResolveBudget bounds Resolve's reads and writes of the guest's firewall.
const portalResolveBudget = 90 * time.Second

// PortalRestoreStaffHandler is the staff side of a portal restore that needs a person: Resolve
// (PORTAL-BACKUP-RESTORE-PLAN.md §7, §8.5).
type PortalRestoreStaffHandler struct {
	q     portalRestoreResolveStore
	guest func(c fiber.Ctx, clusterID uuid.UUID, vmid int32) (client portalResolveClient, node string, err error)
	audit func(c fiber.Ctx, clusterID, machineID uuid.UUID, details json.RawMessage)
}

// NewPortalRestoreStaffHandler creates the handler.
func NewPortalRestoreStaffHandler(queries *db.Queries, eventPub *events.Publisher, encryptionKey string) *PortalRestoreStaffHandler {
	backend := &portalGuestBackend{queries: queries, encryptionKey: encryptionKey, eventPub: eventPub}
	return &PortalRestoreStaffHandler{
		q: queries,
		guest: func(c fiber.Ctx, clusterID uuid.UUID, vmid int32) (portalResolveClient, string, error) {
			vm, err := queries.GetVMByClusterAndVmid(c.Context(), db.GetVMByClusterAndVmidParams{ClusterID: clusterID, Vmid: vmid})
			if err != nil {
				return nil, "", fmt.Errorf("read the guest: %w", err)
			}
			node, _, px, err := backend.resolve(c, vm)
			if err != nil {
				return nil, "", err
			}
			return px, node.Name, nil
		},
		audit: func(c fiber.Ctx, clusterID, machineID uuid.UUID, details json.RawMessage) {
			AuditLog(c, queries, eventPub, ClusterUUID(clusterID), "portal_machine", machineID.String(), "portal_restore_resolved", details)
		},
	}
}

// Resolve handles POST …/portal/restores/:restore_id/resolve: staff say a flagged restore has been
// dealt with. It reads the guest's firewall: equal to what it was before the restore, the flag is
// cleared; different, 409 firewall_differs unless the body says restore_firewall, which writes the
// before-restore firewall back first. Only the machine's newest restore, once it is over and while
// the machine is flagged, can be resolved: an older one's firewall is not the guest's to go back to.
//
// A container that its restore removed, or may have, is resolved once staff have restored it
// (restoredContainer), and is then the customer's again. One set up differently than before the failed restore
// answers 409 settings_differ with the names of the settings and what a handover warns of (containerRisks),
// unless accept_settings holds those names: a yes to another list is not one to this.
func (h *PortalRestoreStaffHandler) Resolve(c fiber.Ctx, p *apischema.Params) error {
	caller, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return fiber.NewError(fiber.StatusUnauthorized, "Authentication required")
	}
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	restoreID, err := parseParamUUID(p.String("restore_id"))
	if err != nil {
		return err
	}
	vmid := int32(p.Int("vmid")) //nolint:gosec // the registry bounds it to 1..999999999
	writeBack, _ := p.OptBool("restore_firewall")
	accepted := slices.Compact(slices.Sorted(slices.Values(p.Strings("accept_settings"))))
	ctx := c.Context()

	rec, err := h.q.GetActivePortalMachineByGuest(ctx, db.GetActivePortalMachineByGuestParams{ClusterID: clusterID, Vmid: vmid})
	if errors.Is(err, pgx.ErrNoRows) {
		return fiber.NewError(fiber.StatusNotFound, "This guest is not handed over")
	}
	if err != nil {
		return fmt.Errorf("read the portal record: %w", err)
	}
	kind := guestKind(rec.GuestType)
	if err := requireMachineView(c, clusterID, rec); err != nil {
		return err
	}
	if err := requireGuestActionPerm(c, "manage", kind, clusterID, "Resolving a restore of a "+kind); err != nil {
		return err
	}
	if writeBack {
		// Writing the firewall back is a firewall change on the guest: it needs what the guest's firewall routes do.
		if err := requireGuestActionPerm(c, "manage", "network", clusterID, "Putting a guest's firewall back"); err != nil {
			return err
		}
	}
	r, err := h.q.GetPortalRestoreForResolve(ctx, db.GetPortalRestoreForResolveParams{ID: restoreID, MachineID: rec.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return fiber.NewError(fiber.StatusNotFound, "That restore is not this machine's")
	}
	if err != nil {
		return fmt.Errorf("read the restore: %w", err)
	}
	switch {
	case r.State != "done" && r.State != "failed":
		return portalFail(c, fiber.StatusConflict, "restore_running", "This restore is still going.", nil)
	case !r.IsLatest || !rec.RestoreAttentionAt.Valid:
		return portalFail(c, fiber.StatusConflict, "not_flagged", "This machine is not waiting for this restore to be resolved.", nil)
	}
	before, err := portalrestore.ParseBefore(r.Before)
	if err != nil {
		slog.Error("portal restore: the restore's before cannot be read", "restore_id", restoreID, "error", err)
		return portalFail(c, fiber.StatusConflict, "before_unreadable", "This restore recorded no firewall to compare with.", nil)
	}

	putBack := rec.GuestType == portal.GuestLXC && (r.Outcome == portalrestore.OutcomeGone || r.Outcome == portalrestore.OutcomeUnknown)
	if putBack {
		// It gives the customer the container staff restored, as confirming its identity does.
		if err := requireHandoverPerms(c, clusterID, kind, handoverNeeds...); err != nil {
			return err
		}
		// One on its way to another cluster is not missing from this one.
		moving, err := h.q.HasPendingPortalMove(ctx, rec.ID)
		if err != nil {
			return fmt.Errorf("read the move: %w", err)
		}
		if moving {
			return staffError(c, errStaffMoving)
		}
	}
	client, node, err := h.guest(c, clusterID, vmid)
	if err != nil && (!putBack || !errors.Is(err, pgx.ErrNoRows)) {
		return withCause(err, fiber.NewError(fiber.StatusServiceUnavailable, "The guest could not be reached. Try again."))
	}
	fctx, cancel := context.WithTimeout(ctx, portalResolveBudget)
	defer cancel()
	var changed, risks []string
	if putBack {
		var refused *resolveRefusal
		changed, risks, err = h.restoredContainer(fctx, client, node, rec, before)
		if errors.As(err, &refused) {
			return portalFail(c, fiber.StatusConflict, refused.slug, refused.msg, nil)
		}
		if err != nil {
			slog.Warn("portal restore: reading the restored container to resolve failed", "restore_id", restoreID, "error", err)
			return fiber.NewError(fiber.StatusServiceUnavailable, "The container could not be read. Try again.")
		}
		if len(changed) > 0 && !slices.Equal(accepted, changed) {
			msg := "The container is set up differently than before the restore: " + strings.Join(changed, ", ") + ". "
			if len(risks) > 0 {
				msg += "It would give its customer a path to the node. "
			}
			return c.Status(fiber.StatusConflict).JSON(fiber.Map{"error": "settings_differ", "settings": changed, "risks": risks,
				"message": msg + "Send accept_settings with these names to give it to the customer as it is."})
		}
	}
	have, err := portalrestore.ReadFirewall(fctx, client, node, rec.GuestType, int(vmid))
	if err != nil {
		slog.Warn("portal restore: reading the firewall to resolve failed", "restore_id", restoreID, "error", err)
		return fiber.NewError(fiber.StatusServiceUnavailable, "The guest's firewall could not be read. Try again.")
	}
	wrote := false
	if !have.Equal(*before.Firewall) {
		if !writeBack {
			return portalFail(c, fiber.StatusConflict, "firewall_differs",
				"The guest's firewall is not what it was before the restore. Send restore_firewall to put it back.", nil)
		}
		// Only onto the guest the record is for: a VMID reused by another guest is nobody's to write to.
		// A guest that could not be read is not another guest. (restoredContainer has looked already.)
		if !putBack {
			err = h.requireAvailable(ctx, rec)
		}
		switch {
		case errors.Is(err, errStaffIdentityChanged):
			return portalFail(c, fiber.StatusConflict, "identity_changed", "The guest on this VMID is not the machine that was handed over.", nil)
		case err != nil:
			slog.Warn("portal restore: reading the guest to resolve failed", "restore_id", restoreID, "error", err)
			return fiber.NewError(fiber.StatusServiceUnavailable, "The guest could not be read. Try again.")
		}
		if err := portalrestore.WriteFirewall(fctx, client, node, rec.GuestType, int(vmid), have, *before.Firewall); err != nil {
			slog.Warn("portal restore: putting the firewall back failed", "restore_id", restoreID, "error", err)
			return fiber.NewError(fiber.StatusBadGateway, "The firewall could not be put back. Check it on the guest.")
		}
		again, err := portalrestore.ReadFirewall(fctx, client, node, rec.GuestType, int(vmid))
		if err != nil || !again.Equal(*before.Firewall) {
			return withCause(err, fiber.NewError(fiber.StatusBadGateway, "The firewall still differs after it was put back. Check it on the guest."))
		}
		wrote = true
	}
	if _, err := h.q.ResolvePortalRestore(ctx, db.ResolvePortalRestoreParams{ID: restoreID, MachineID: rec.ID,
		UserID: ClusterUUID(caller), Confirmed: putBack}); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return portalFail(c, fiber.StatusConflict, "not_flagged", "This restore was resolved already.", nil)
		}
		return fmt.Errorf("resolve the restore: %w", err)
	}
	extra := map[string]any{"machine_id": rec.ID.String(), "vmid": vmid, "restore_id": restoreID.String(),
		"outcome": r.Outcome, "firewall_restored": wrote, "identity_confirmed": putBack}
	if len(changed) > 0 {
		extra["settings_changed"] = changed
		if len(risks) > 0 { // what the container reaches now; the yes names the settings only
			extra["risks"] = risks
		}
	}
	details, _ := json.Marshal(extra)
	h.audit(c, clusterID, rec.ID, details)
	return c.JSON(fiber.Map{"resolved": true, "firewall_restored": wrote})
}

// resolveRefusal is why a container cannot be resolved yet.
type resolveRefusal struct{ slug, msg string }

func (e *resolveRefusal) Error() string { return e.msg }

// restoredContainer refuses unless staff's restore of the record's container has ended and left it on
// the VMID with the identity it had. changed names the settings that differ from before the failed restore,
// and when some do, risks is the container's access to its node.
func (h *PortalRestoreStaffHandler) restoredContainer(ctx context.Context, px portalResolveClient, node string, rec db.PortalMachine, before portalrestore.Before) (changed, risks []string, err error) {
	missing := &resolveRefusal{"restore_first", fmt.Sprintf("Restore a backup to VMID %d first.", rec.Vmid)}
	busy := &resolveRefusal{"container_busy", fmt.Sprintf("The container on VMID %d is still being restored, or it is locked. Try again in a minute.", rec.Vmid)}
	if node == "" {
		return nil, nil, missing
	}
	// A restore whose end is not recorded yet would put the record in review after this answer.
	tasks, err := h.q.ListRunningTaskHistoryByCluster(ctx, rec.ClusterID)
	if err != nil {
		return nil, nil, fmt.Errorf("look for a running restore: %w", err)
	}
	for _, t := range tasks {
		if taskTypeFromUPID(t.Upid) == "vzrestore" && vmidFromUPID(t.Upid) == int(rec.Vmid) {
			return nil, nil, busy
		}
	}
	cfg, err := px.GetCTConfig(ctx, node, int(rec.Vmid))
	if proxmox.IsGuestConfigMissingError(err) {
		return nil, nil, missing
	}
	if err != nil {
		return nil, nil, err
	}
	if _, locked := cfg["lock"]; locked {
		return nil, nil, busy
	}
	now := portal.FactsFromLive(cfg, portal.GuestLXC)
	if now.UID != rec.PveUid {
		return nil, nil, &resolveRefusal{"other_container", fmt.Sprintf(
			"The container on VMID %d is not the one that was handed over. Restore one of its own backups to VMID %d, with Unique off.", rec.Vmid, rec.Vmid)}
	}
	if now.Template {
		return nil, nil, &resolveRefusal{"guest_is_template", fmt.Sprintf(
			"VMID %d is a template now, and a template cannot be handed over. Delete it and restore one of the container's own backups there.", rec.Vmid)}
	}
	// The inventory may still hold the identity the container had during the restore. The customer's
	// next look reads it there, and with the flag gone it would end the handover.
	rec.ReviewNeededAt = pgtype.Timestamptz{}
	switch err := h.requireAvailable(ctx, rec); {
	case errors.Is(err, errStaffIdentityChanged):
		return nil, nil, busy
	case err != nil:
		return nil, nil, err
	}
	if changed = portalrestore.SettingsDiff(now, before.Facts); len(changed) == 0 {
		return nil, nil, nil
	}
	pending, err := px.GetGuestPending(ctx, node, "lxc", int(rec.Vmid))
	if err != nil {
		return nil, nil, err
	}
	return changed, containerRisks(containerState{Config: cfg, Pending: pending}), nil
}

// requireAvailable reports errStaffIdentityChanged unless the guest on the record's VMID is, by the portal's own
// identity rule once the restore is resolved, the record's machine, and another error when it cannot be read.
func (h *PortalRestoreStaffHandler) requireAvailable(ctx context.Context, rec db.PortalMachine) error {
	vm, err := h.q.GetVMByClusterAndVmid(ctx, db.GetVMByClusterAndVmidParams{ClusterID: rec.ClusterID, Vmid: rec.Vmid})
	var g *portal.Guest
	switch {
	case err == nil:
		g = portal.GuestOf(vm)
	case !errors.Is(err, pgx.ErrNoRows):
		return fmt.Errorf("read the guest: %w", err)
	}
	if portal.Decide(portal.Record{PveUID: rec.PveUid, GuestFirstSeen: rec.GuestFirstSeen, GuestType: rec.GuestType, ReviewNeeded: rec.ReviewNeededAt.Valid}, g).State != portal.Available {
		return errStaffIdentityChanged
	}
	return nil
}
