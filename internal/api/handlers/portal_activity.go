package handlers

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/auth"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/portal"
	"github.com/bigjakk/nexara/internal/safeconv"
)

// portalActivityActions maps the audit action names that make up a machine's Activity to the
// portal's words. Everything else the audit log holds about a guest (migrations,
// configuration, disks, HA) is backend and is never listed.
var portalActivityActions = map[string]string{
	"start": "power.start", "shutdown": "power.shutdown", "stop": "power.stop",
	"reboot": "power.reboot", "reset": "power.reset", "resume": "power.resume",
	"console_token_mint": "console.open",
	"snapshot_create":    "snapshot.create", "snapshot_rollback": "snapshot.rollback", "snapshot_delete": "snapshot.delete",
	"portal_password_reset": "password.reset", "agent_set_user_password": "password.reset",
	"portal_member_add": "person.add", "portal_member_update": "person.update",
	"portal_member_remove": "person.remove", "portal_member_leave": "person.leave",
	"backup_restored": "backup.restore",
	"backup_created":  "backup.create", "backup_deleted": "backup.delete", "backup_skipped": "backup.skip",
}

// portalActivityFailed are the actions a failed attempt is filed under: the same words, outcome failed.
var portalActivityFailed = map[string]string{
	"start_failed": "power.start", "shutdown_failed": "power.shutdown", "stop_failed": "power.stop",
	"reboot_failed": "power.reboot", "reset_failed": "power.reset", "resume_failed": "power.resume",
	"portal_password_reset_failed": "password.reset",
	"snapshot_create_failed":       "snapshot.create", "snapshot_rollback_failed": "snapshot.rollback", "snapshot_delete_failed": "snapshot.delete",
	"backup_restored_failed": "backup.restore",
	"backup_created_failed":  "backup.create", "backup_deleted_failed": "backup.delete",
}

// portalNativeActions are the power actions read from rows Proxmox's own task ingest filed
// (work done in Proxmox's interface or CLI): the provider's, and only these.
var portalNativeActions = []string{"reboot", "reset", "resume", "shutdown", "start", "stop"}

// portalPeopleActions are filed on the machine, not the guest.
func portalPeopleAction(action string) bool {
	switch action {
	case "portal_member_add", "portal_member_update", "portal_member_remove", "portal_member_leave":
		return true
	}
	return false
}

var portalGuestActionNames, portalMachineActionNames = func() (guest, machine []string) {
	for k := range portalActivityActions {
		if portalPeopleAction(k) {
			machine = append(machine, k)
		} else {
			guest = append(guest, k)
		}
	}
	for k := range portalActivityFailed {
		guest = append(guest, k)
	}
	slices.Sort(guest)
	slices.Sort(machine)
	return guest, machine
}()

var portalStatusActions = map[string]string{
	"running": "state.running", "stopped": "state.stopped", "suspended": "state.paused", "paused": "state.paused",
}

// PortalActivityStore is the database side of the Activity route.
type PortalActivityStore interface {
	LifecycleEvents(ctx context.Context, clusterID uuid.UUID, vmid int32) ([]db.ListGuestLifecycleEventsRow, error)
	Feed(ctx context.Context, arg db.ListPortalActivityParams) ([]db.ListPortalActivityRow, error)
}

type portalActivityQueries struct{ q *db.Queries }

func (s portalActivityQueries) LifecycleEvents(ctx context.Context, clusterID uuid.UUID, vmid int32) ([]db.ListGuestLifecycleEventsRow, error) {
	return s.q.ListGuestLifecycleEvents(ctx, db.ListGuestLifecycleEventsParams{ClusterID: ClusterUUID(clusterID), Vmids: []int32{vmid}})
}

func (s portalActivityQueries) Feed(ctx context.Context, arg db.ListPortalActivityParams) ([]db.ListPortalActivityRow, error) {
	return s.q.ListPortalActivity(ctx, arg)
}

// PortalActivityHandler serves a machine's Activity: what was done to it, in the portal's words.
// Rows carry no node, UPID, task or staff name.
type PortalActivityHandler struct {
	store PortalActivityStore
}

// NewPortalActivityHandler creates the portal Activity handler over the database.
func NewPortalActivityHandler(queries *db.Queries) *PortalActivityHandler {
	return &PortalActivityHandler{store: portalActivityQueries{q: queries}}
}

type portalActivityEvent struct {
	Time       time.Time `json:"time"`
	Action     string    `json:"action"`
	Outcome    string    `json:"outcome"`
	Actor      string    `json:"actor"`
	ActorEmail *string   `json:"actor_email"`
	Subject    *string   `json:"subject"`
}

// portalActivityStart is where the feed begins: the later of the guest's lifecycle cutoff and the
// start of the current owner's tenure, so neither a previous guest on the VMID nor a previous
// owner is shown. The cutoff is inclusive only when it is the later of the two.
func portalActivityStart(events []db.ListGuestLifecycleEventsRow, tenure time.Time) (time.Time, bool) {
	cutoff, inclusive := guestHistoryCutoff(events)
	if cutoff.Valid && cutoff.Time.After(tenure) {
		return cutoff.Time, inclusive
	}
	return tenure, false
}

// portalActivityEventOf maps one row to the portal's event, or false for a row that is not one
// (an action that is not in the vocabulary).
func portalActivityEventOf(r db.ListPortalActivityRow, caller uuid.UUID) (portalActivityEvent, bool) {
	ev := portalActivityEvent{Time: r.At, Outcome: "ok", Actor: "system"}
	switch r.Kind {
	case "status":
		action, ok := portalStatusActions[r.Action]
		if !ok {
			return ev, false
		}
		ev.Action = action
		return ev, true
	case "audit":
	default:
		return ev, false
	}
	if action, ok := portalActivityActions[r.Action]; ok {
		ev.Action = action
	} else if action, ok := portalActivityFailed[r.Action]; ok {
		ev.Action, ev.Outcome = action, "failed"
	} else {
		return ev, false
	}
	switch {
	case r.RecordedOutcome == "failed" || r.RecordedOutcome == "refused":
		ev.Outcome = "failed"
	case ev.Outcome == "ok" && r.TaskStatus != "":
		if o := historyTaskOutcome(r.TaskStatus, r.TaskExitStatus, ""); o != "" {
			ev.Outcome = o
		}
	}
	// A portal restore follows its own record, not the bare task: the task can succeed while putting the
	// provider's settings back fails (finalize_failed), and the machine's Overview then says it did not finish.
	switch r.RestoreState {
	case "":
	case "dispatching", "running", "finalizing":
		ev.Outcome = historyOutcomeRunning
	default:
		ev.Outcome = historyOutcomeFailed
		if r.RestoreOutcome == "restored" {
			ev.Outcome = historyOutcomeOK
		}
	}
	// Who: a row the portal wrote is its account's, named by the address even once that person has
	// left; every other row with an account is the provider's (staff acting on the guest, even
	// an account that is also a member), never an address.
	switch {
	case r.Native:
		ev.Actor = "provider"
	case !r.UserID.Valid:
	case r.ViaPortal && r.UserID.Bytes == auth.SystemUserID: // the schedule and rotation: never a person's address
		ev.Actor = "system"
	case r.ViaPortal && r.UserID.Bytes == caller:
		ev.Actor = "you"
	case r.ViaPortal:
		ev.Actor = "member"
		if r.ActorEmail != "" {
			e := portal.DisplayAddress(r.ActorEmail)
			ev.ActorEmail = &e
		}
	default:
		ev.Actor = "provider"
	}
	subject := ""
	switch ev.Action {
	case "snapshot.create", "snapshot.rollback", "snapshot.delete":
		subject = portalName(r.SnapName)
	case "backup.restore", "backup.delete", "backup.skip":
		// A restore or delete records its backup's time (a staff restore, the provider's row, has none); a
		// skipped run records the time it was due.
		subject = r.BackupTime
	case "person.add", "person.update", "person.remove":
		subject = portal.DisplayAddress(r.TargetEmail)
	}
	if subject != "" {
		ev.Subject = &subject
	}
	return ev, true
}

// portalCursor is the page cursor: the last item's time and id, "<time>|<id>". A bare time
// is accepted too and bounds by the time alone.
func portalCursor(at time.Time, id string) string { return at.Format(time.RFC3339Nano) + "|" + id }

func parsePortalCursor(raw string) (pgtype.Timestamptz, pgtype.Text, error) {
	ts, id, hasID := strings.Cut(raw, "|")
	t, err := time.Parse(time.RFC3339Nano, ts)
	if err != nil || hasID && (id == "" || len(id) > 64) {
		return pgtype.Timestamptz{}, pgtype.Text{}, errors.New("bad cursor")
	}
	return pgtype.Timestamptz{Time: t, Valid: true}, pgtype.Text{String: id, Valid: hasID}, nil
}

// List handles GET /api/v1/portal/machines/:machine_id/activity.
func (h *PortalActivityHandler) List(c fiber.Ctx, p *apischema.Params) error {
	a, guest, err := portalGuestFor(c, portal.ActivityRead)
	if err != nil {
		return err
	}
	caller, _ := c.Locals("user_id").(uuid.UUID)
	limit := int(min(max(p.Int("limit"), 1), 100))
	var before pgtype.Timestamptz
	var beforeID pgtype.Text
	if raw, ok := p.OptString("before"); ok && raw != "" {
		var perr error
		if before, beforeID, perr = parsePortalCursor(raw); perr != nil {
			return slugError{err: fiber.NewError(fiber.StatusUnprocessableEntity, "before must be a next_before from a previous answer, or a time like 2026-01-02T03:04:05Z"), slug: "invalid_before"}
		}
	}
	lifecycle, err := h.store.LifecycleEvents(c.Context(), guest.ClusterID, guest.Vmid)
	if err != nil {
		slog.Error("portal activity: reading the guest's history failed", "machine_id", a.MachineID, "error", err)
		return fiber.NewError(fiber.StatusServiceUnavailable, "Portal check failed")
	}
	after, inclusive := portalActivityStart(lifecycle, a.HistoryFrom())
	// The machine's own people rows are not the VMID's: a move leaves them on the tenure.
	machineAfter, machineInclusive := after, inclusive
	if a.HistoryFrom().After(a.HandedOverAt) {
		machineAfter, machineInclusive = portalActivityStart(nil, a.HandedOverAt)
	}
	rows, err := h.store.Feed(c.Context(), db.ListPortalActivityParams{
		MachineID: a.MachineID, ClusterID: ClusterUUID(guest.ClusterID), Vmid: pgtype.Int4{Int32: guest.Vmid, Valid: true},
		Actions: portalGuestActionNames, MachineActions: portalMachineActionNames,
		NativeActions: portalNativeActions, After: after, Inclusive: inclusive,
		MachineAfter: machineAfter, MachineInclusive: machineInclusive, Before: before, BeforeID: beforeID,
		RowLimit: safeconv.Int32(limit + 1), Limit: safeconv.Int32(limit + 1),
	})
	if err != nil {
		slog.Error("portal activity: reading the feed failed", "machine_id", a.MachineID, "error", err)
		return fiber.NewError(fiber.StatusServiceUnavailable, "Portal check failed")
	}
	items := make([]portalActivityEvent, 0, len(rows))
	var lastAt time.Time
	var lastID string
	for _, r := range rows {
		ev, ok := portalActivityEventOf(r, caller)
		if !ok {
			continue
		}
		if len(items) == limit { // one more than a page: there is a next one
			return c.JSON(fiber.Map{"items": items, "next_before": portalCursor(lastAt, lastID)})
		}
		items = append(items, ev)
		lastAt, lastID = r.At, r.ID
	}
	return c.JSON(fiber.Map{"items": items, "next_before": nil})
}
