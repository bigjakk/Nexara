package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/portal"
	"github.com/bigjakk/nexara/internal/portalbackup"
)

// The customer-made backups' routes: Back up now, delete a backup made in the portal, and the schedule
// (PORTAL-BACKUP-RESTORE-PLAN.md §19). Nothing of the backend reaches an answer: every refusal is one of
// the fixed codes below, and the precise reason goes only to the staff audit row (portal_backup_refused).

// portalBackupEngine is what the routes and the listing use of the engine.
type portalBackupEngine interface {
	Start(ctx context.Context, req portalbackup.StartRequest, track portalbackup.Tracker) (portalbackup.Started, error)
	Delete(ctx context.Context, req portalbackup.DeleteRequest, track portalbackup.Tracker) (portalbackup.DeleteResult, error)
	FindRow(ctx context.Context, machineID uuid.UUID, storage, keyNode, volid string) (uuid.UUID, string, bool, error)
	Marks(ctx context.Context, machineID, caller uuid.UUID, keys []portalbackup.MarkKey) (map[portalbackup.MarkKey]portalbackup.Mark, error)
	Summarize(ctx context.Context, machineID uuid.UUID) (portalbackup.Summary, error)
	CanSchedule(ctx context.Context, guest db.Vm) error
}

// portalBackupMadeStore is the routes' own reads and writes besides the engine's.
type portalBackupMadeStore interface {
	portalBackupStore
	GetPortalMachineBackupState(ctx context.Context, machineID uuid.UUID) (db.GetPortalMachineBackupStateRow, error)
	GetLivePortalBackupTarget(ctx context.Context, arg db.GetLivePortalBackupTargetParams) (string, error)
	SetPortalMachineBackupSchedule(ctx context.Context, arg db.SetPortalMachineBackupScheduleParams) (int64, error)
}

// portalBackupAnswers are the codes of the customer-made backups' own refusals (PLAN-P4 Decision 13);
// the codes the restore routes share (restore_running, machine_busy, needs_provider, backup_not_found,
// check_failed) answer through portalRestoreRefusal, with the same texts.
var portalBackupAnswers = map[string]struct {
	status int
	text   string
}{
	portalbackup.CodeBackupsOff:      {fiber.StatusConflict, "Your provider does not offer backups for this machine"},
	portalbackup.CodeBackupRunning:   {fiber.StatusConflict, "A backup of this machine is already running"},
	portalbackup.CodeUnavailableNow:  {fiber.StatusConflict, "Backups are unavailable right now. Try again later"},
	portalbackup.CodeTooManyBackups:  {fiber.StatusTooManyRequests, "This machine has had today's backups"},
	portalbackup.CodeBackupsBusy:     {fiber.StatusTooManyRequests, "Too many backups are running. Try again later"},
	portalbackup.CodeNotPortalBackup: {fiber.StatusConflict, "Only backups made in the portal can be deleted"},
	portalbackup.CodeBackupProtected: {fiber.StatusConflict, "Your provider protected this backup"},
	portalbackup.CodeBackupDeleting:  {fiber.StatusConflict, "This backup is being deleted"},
	portalbackup.CodeStopFirst:       {fiber.StatusConflict, "This machine can only be backed up while it is stopped. Stop it first, or ask your provider"},
	portalbackup.CodeNoLiveBackups:   {fiber.StatusConflict, "This machine can't be backed up while it runs, so a schedule won't work. Ask your provider"},
	portalbackup.CodeStoppedBackup: {fiber.StatusConflict, "This machine is backed up while it is off. If it is started before its backup has run, it is shut down " +
		"until the backup is done. Send accept_stopped to go ahead"},
}

// portalBackupRefusal is the one fixed answer of an engine code.
func portalBackupRefusal(code string) error {
	if a, ok := portalBackupAnswers[code]; ok {
		var fe *fiber.Error
		switch a.status {
		case fiber.StatusTooManyRequests:
			fe = fiber.NewError(fiber.StatusTooManyRequests, a.text)
		default:
			fe = fiber.NewError(fiber.StatusConflict, a.text)
		}
		return slugError{err: fe, slug: code}
	}
	switch portal.Code(code) {
	case codeRestoreRunning, portal.CodeMachineBusy, portal.CodeNeedsProvider, portal.CodeBackupNotFound, portal.CodeCheckFailed:
		return portalRestoreRefusal(portal.Code(code))
	}
	return portalRestoreRefusal(portal.CodeCheckFailed) // the engine's internal codes never reach a person
}

// PortalBackupMadeHandler serves Back up now, the delete of a backup made in the portal and the schedule.
type PortalBackupMadeHandler struct {
	eng   portalBackupEngine
	store portalBackupMadeStore
	now   func() time.Time
	// audit files one row on the guest; track records a person's dispatched task. Set to the real
	// AuditLog and TrackTask; a test swaps them.
	audit func(c fiber.Ctx, guest db.Vm, action string, details map[string]any)
	track func(c fiber.Ctx, p TrackTaskParams)
}

// NewPortalBackupMadeHandler creates the handler over the database and the engine.
func NewPortalBackupMadeHandler(queries *db.Queries, eng *portalbackup.Engine, eventPub *events.Publisher) *PortalBackupMadeHandler {
	return &PortalBackupMadeHandler{eng: eng, store: queries, now: time.Now,
		audit: func(c fiber.Ctx, guest db.Vm, action string, details map[string]any) {
			raw, _ := json.Marshal(details)
			AuditLog(c, queries, eventPub, ClusterUUID(guest.ClusterID), guestKind(guest.Type), guest.ID.String(), action, raw)
		},
		track: func(c fiber.Ctx, p TrackTaskParams) { TrackTask(c, queries, eventPub, p) }}
}

// refused answers an engine error: a refusal as its fixed code, audited for staff (portal_backup_refused,
// with the precise reason) unless the engine already audited it; anything else as the fixed 503.
func (h *PortalBackupMadeHandler) refused(c fiber.Ctx, guest db.Vm, err error) error {
	var ref *portalbackup.Refusal
	if !errors.As(err, &ref) {
		slog.Error("portal backups: a request failed", "vmid", guest.Vmid, "error", err)
		return portalRestoreRefusal(portal.CodeCheckFailed)
	}
	if !ref.Audited {
		h.audit(c, guest, "portal_backup_refused", map[string]any{"vmid": guest.Vmid, "via": "portal", "code": ref.Code, "reason": ref.Reason})
	}
	slog.Info("portal backups: refused", "vmid", guest.Vmid, "code", ref.Code, "reason", ref.Reason)
	return portalBackupRefusal(ref.Code)
}

// tracker records a person's task through TrackTask, as every other dispatched task is recorded.
func (h *PortalBackupMadeHandler) tracker(c fiber.Ctx, guest db.Vm) portalbackup.Tracker {
	return func(_ context.Context, t portalbackup.Task) {
		extra := t.Extra()
		delete(extra, "machine_id")
		h.track(c, TrackTaskParams{
			ClusterID: t.ClusterID, Node: t.Node, ResourceType: guestKind(guest.Type), ResourceID: guest.ID.String(), ResourceName: guest.Name,
			Action: t.Action(), UPID: t.UPID, TaskType: t.TaskType(), Description: t.Description(), Extra: extra,
		})
	}
}

// Create handles POST /api/v1/portal/machines/:machine_id/backups: Back up now.
func (h *PortalBackupMadeHandler) Create(c fiber.Ctx, p *apischema.Params) error {
	a, guest, err := portalGuestFor(c, portal.BackupCreate)
	if err != nil {
		return err
	}
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return fiber.NewError(fiber.StatusUnauthorized, "Authentication required")
	}
	accept, _ := p.OptBool("accept_stopped")
	started, err := h.eng.Start(c.Context(), portalbackup.StartRequest{MachineID: a.MachineID, Actor: portalbackup.Actor{UserID: userID},
		AcceptStopped: accept}, h.tracker(c, guest))
	if err != nil {
		return h.refused(c, guest, err)
	}
	return c.Status(fiber.StatusAccepted).JSON(fiber.Map{"backup": fiber.Map{
		"id": started.ID, "state": started.State, "started_at": started.StartedAt.UTC().Format(time.RFC3339)}})
}

// Delete handles DELETE /api/v1/portal/machines/:machine_id/backups/:backup_id: only a backup made in
// the portal, found through the listing's own eligibility like a restore's.
func (h *PortalBackupMadeHandler) Delete(c fiber.Ctx, p *apischema.Params) error {
	a, guest, err := portalGuestFor(c, portal.BackupDelete)
	if err != nil {
		return err
	}
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return fiber.NewError(fiber.StatusUnauthorized, "Authentication required")
	}
	backupID, perr := uuid.Parse(p.String("backup_id"))
	if perr != nil {
		return portalRestoreRefusal(portal.CodeBackupNotFound)
	}
	ctx := c.Context()
	set, err := loadPortalBackups(ctx, h.store, a.MachineID, guest)
	if err != nil {
		return err
	}
	var fact *db.BackupFact
	for _, b := range set.Res.Backups {
		if f := set.Facts[b.Key]; f != nil && f.ID == backupID {
			fact = f
			break
		}
	}
	if fact == nil {
		return portalRestoreRefusal(portal.CodeBackupNotFound)
	}
	rowID, state, found, err := h.eng.FindRow(ctx, a.MachineID, fact.Storage, fact.Node, fact.Volid)
	if err != nil {
		return h.refused(c, guest, err)
	}
	switch {
	case !found:
		return h.refused(c, guest, &portalbackup.Refusal{Code: portalbackup.CodeNotPortalBackup, Reason: "no_portal_row"})
	case state == "deleting":
		return h.refused(c, guest, &portalbackup.Refusal{Code: portalbackup.CodeBackupDeleting, Reason: "deleting"})
	case state == "running": // just made: its backup is settled by the reconcile in a moment
		return h.refused(c, guest, &portalbackup.Refusal{Code: portalbackup.CodeBackupRunning, Reason: "backup_settling"})
	}
	res, err := h.eng.Delete(ctx, portalbackup.DeleteRequest{MachineID: a.MachineID, BackupRowID: rowID, Actor: portalbackup.Actor{UserID: userID}}, h.tracker(c, guest))
	if err != nil {
		return h.refused(c, guest, err)
	}
	return c.Status(fiber.StatusAccepted).JSON(fiber.Map{"state": res.State})
}

// scheduleJSON is the schedule as the portal sees it. The schedule is "off", "daily" or "weekly"; the
// weekday (0 is Sunday) and the hour are UTC, and minute is the one Nexara picked for the machine.
func scheduleJSON(m db.GetPortalMachineBackupStateRow) fiber.Map {
	schedule := portalScheduleName(m.BackupSchedule)
	var next any
	if m.BackupNextAt.Valid {
		next = m.BackupNextAt.Time.UTC().Format(time.RFC3339)
	}
	return fiber.Map{"schedule": schedule, "weekday": m.BackupWeekday, "hour": m.BackupHour,
		"minute": portalbackup.ScheduleMinute(m.ID), "next_at": next}
}

// GetSchedule handles GET /api/v1/portal/machines/:machine_id/backup-schedule.
func (h *PortalBackupMadeHandler) GetSchedule(c fiber.Ctx, _ *apischema.Params) error {
	a, _, err := portalGuestFor(c, portal.BackupRead)
	if err != nil {
		return err
	}
	m, err := h.store.GetPortalMachineBackupState(c.Context(), a.MachineID)
	if err != nil {
		return portalBackupUnavailable("reading the schedule", err)
	}
	return c.JSON(scheduleJSON(m))
}

// PutSchedule handles PUT /api/v1/portal/machines/:machine_id/backup-schedule.
func (h *PortalBackupMadeHandler) PutSchedule(c fiber.Ctx, p *apischema.Params) error {
	a, guest, err := portalGuestFor(c, portal.BackupCreate)
	if err != nil {
		return err
	}
	ctx := c.Context()
	m, err := h.store.GetPortalMachineBackupState(ctx, a.MachineID)
	if err != nil {
		return portalBackupUnavailable("reading the schedule", err)
	}
	schedule := p.String("schedule")
	if schedule == "off" {
		schedule = portalbackup.ScheduleOff
	}
	weekday, hour := int16(p.Int("weekday")), int16(p.Int("hour")) //nolint:gosec // the registry bounds them to 0..6 and 0..23
	var next pgtype.Timestamptz
	if schedule != portalbackup.ScheduleOff {
		// Turning a schedule on needs backups to be on for the machine: a target chosen that is still a backup
		// storage of the cluster on the guest's node, a limit, a known guest.
		target := db.GetLivePortalBackupTargetParams{ClusterID: m.ClusterID, NodeID: guest.NodeID}
		if _, terr := h.store.GetLivePortalBackupTarget(ctx, target); errors.Is(terr, pgx.ErrNoRows) || m.BackupLimit == 0 || m.PveUid == "" {
			return h.refused(c, guest, &portalbackup.Refusal{Code: portalbackup.CodeBackupsOff, Reason: "schedule_while_off"})
		} else if terr != nil {
			return portalBackupUnavailable("reading the target storage", terr)
		}
		if err := h.eng.CanSchedule(ctx, guest); err != nil {
			return h.refused(c, guest, err)
		}
		if t := portalbackup.NextRun(schedule, int(weekday), int(hour), portalbackup.ScheduleMinute(a.MachineID), h.now()); !t.IsZero() {
			next = pgtype.Timestamptz{Time: t, Valid: true}
		}
	}
	n, err := h.store.SetPortalMachineBackupSchedule(ctx, db.SetPortalMachineBackupScheduleParams{
		ID: a.MachineID, Schedule: schedule, Weekday: weekday, Hour: hour, NextAt: next})
	if err != nil || n == 0 {
		return portalBackupUnavailable("saving the schedule", errors.Join(err, errors.New("no row")))
	}
	h.audit(c, guest, "portal_backup_schedule_update", map[string]any{"vmid": guest.Vmid, "via": "portal", "schedule": p.String("schedule"), "weekday": weekday, "hour": hour})
	m.BackupSchedule, m.BackupWeekday, m.BackupHour, m.BackupNextAt = schedule, weekday, hour, next
	return c.JSON(scheduleJSON(m))
}

// ownBackups is the listing's own_backups: whether the machine can make backups, how many it holds and
// may keep, the Back up now requests left today, the open backup and whether staff hold the machine.
func ownBackups(ctx context.Context, eng portalBackupEngine, store portalBackupMadeStore, a portal.Access, set portalBackupSet) (fiber.Map, error) {
	sum, err := eng.Summarize(ctx, a.MachineID)
	if err != nil {
		return nil, err
	}
	available := false
	if !set.Empty && a.BackupLimit > 0 && !portal.Denied(a.Denied, portal.BackupCreate) && set.Scope.PveUid != "" {
		target := db.GetLivePortalBackupTargetParams{ClusterID: set.Scope.ClusterID, NodeID: set.Node.ID}
		if _, terr := store.GetLivePortalBackupTarget(ctx, target); terr == nil {
			available = true
		} else if !errors.Is(terr, pgx.ErrNoRows) {
			return nil, terr
		}
	}
	var running any
	if sum.Running != nil {
		running = fiber.Map{"started_at": sum.Running.StartedAt.UTC().Format(time.RFC3339), "scheduled": sum.Running.Scheduled}
	}
	var failed any
	if f := sum.LastFailure; f != nil {
		failed = fiber.Map{"at": f.At.UTC().Format(time.RFC3339), "scheduled": f.Scheduled}
	}
	// held is the raw hold after a restore (restore_attention_at), which backups wait for even when the
	// customer may retry the restore.
	return fiber.Map{"available": available, "count": sum.Count, "limit": sum.Limit, "left_today": sum.LeftToday, "running": running, "held": a.RestoreAttention, "last_failure": failed}, nil
}

// portalBackupMarkKey is a listed backup's place, as the engine keys its rows.
func portalBackupMarkKey(f *db.BackupFact) portalbackup.MarkKey {
	return portalbackup.MarkKey{Storage: f.Storage, Node: f.Node, Volid: f.Volid}
}

// portalScheduleName is a stored schedule as the API names it: "" is off.
func portalScheduleName(stored string) string {
	if stored == portalbackup.ScheduleOff {
		return "off"
	}
	return stored
}
