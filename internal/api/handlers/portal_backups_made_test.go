package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/portal"
	"github.com/bigjakk/nexara/internal/portal/portaltest"
	"github.com/bigjakk/nexara/internal/portalbackup"
)

// fakeBackupEngine answers the routes' engine calls and records what it was asked.
type fakeBackupEngine struct {
	startErr, deleteErr error
	scheduleErr         error
	rowFound            bool
	rowState            string
	started             portalbackup.Started
	starts              []portalbackup.StartRequest
	deletes             []portalbackup.DeleteRequest
	found               []string // the storage|node|volid FindRow was asked for
	marks               map[portalbackup.MarkKey]portalbackup.Mark
	summary             portalbackup.Summary
}

func (f *fakeBackupEngine) Start(ctx context.Context, r portalbackup.StartRequest, track portalbackup.Tracker) (portalbackup.Started, error) {
	f.starts = append(f.starts, r)
	if f.startErr != nil {
		return portalbackup.Started{}, f.startErr
	}
	track(ctx, portalbackup.Task{Kind: portalbackup.TaskCreate, Node: "pve-01", VMID: 100, UPID: "UPID:pve-01:1:2:3:vzdump:100:u@pve:", Storage: "store-sentinel"})
	return f.started, nil
}

func (f *fakeBackupEngine) Delete(ctx context.Context, r portalbackup.DeleteRequest, track portalbackup.Tracker) (portalbackup.DeleteResult, error) {
	f.deletes = append(f.deletes, r)
	if f.deleteErr != nil {
		return portalbackup.DeleteResult{}, f.deleteErr
	}
	track(ctx, portalbackup.Task{Kind: portalbackup.TaskDelete, Node: "pve-01", VMID: 100, UPID: "UPID:pve-01:1:2:3:imgdel:100:u@pve:", Volid: restoreVolid})
	return portalbackup.DeleteResult{ID: r.BackupRowID, State: "deleting"}, nil
}

func (f *fakeBackupEngine) FindRow(_ context.Context, _ uuid.UUID, storage, keyNode, volid string) (uuid.UUID, string, bool, error) {
	f.found = append(f.found, storage+"|"+keyNode+"|"+volid)
	return uuid.New(), f.rowState, f.rowFound, nil
}

func (f *fakeBackupEngine) Marks(_ context.Context, _, _ uuid.UUID, keys []portalbackup.MarkKey) (map[portalbackup.MarkKey]portalbackup.Mark, error) {
	out := map[portalbackup.MarkKey]portalbackup.Mark{}
	for _, k := range keys {
		out[k] = portalbackup.Mark{Origin: portalbackup.OriginProvider}
		if m, ok := f.marks[k]; ok {
			out[k] = m
		}
	}
	return out, nil
}

func (f *fakeBackupEngine) CanSchedule(context.Context, db.Vm) error { return f.scheduleErr }

func (f *fakeBackupEngine) Summarize(context.Context, uuid.UUID) (portalbackup.Summary, error) {
	return f.summary, nil
}

type madeWorld struct {
	*restoreWorld
	eng     *fakeBackupEngine
	audits  []string
	tracked []TrackTaskParams
	now     time.Time
}

func newMadeWorld(t *testing.T) *madeWorld {
	t.Helper()
	w := &madeWorld{restoreWorld: newRestoreWorld(t), eng: &fakeBackupEngine{rowFound: true, rowState: "present"}, now: time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)}
	w.store.facts[0].Storage = "store-sentinel"
	w.store.target, w.store.targetNode = "store-sentinel", portaltest.NodeID
	w.store.state = db.GetPortalMachineBackupStateRow{ID: w.id, ClusterID: portaltest.ClusterID, PveUid: restoreUID, BackupLimit: 3}
	w.eng.started = portalbackup.Started{ID: uuid.New(), State: "running", StartedAt: w.now}
	h := &PortalBackupMadeHandler{eng: w.eng, store: &w.store.fakeBackupStore, now: func() time.Time { return w.now },
		audit: func(_ fiber.Ctx, _ db.Vm, action string, d map[string]any) {
			raw, _ := json.Marshal(d)
			w.audits = append(w.audits, action+" "+string(raw))
		},
		track: func(_ fiber.Ctx, p TrackTaskParams) { w.tracked = append(w.tracked, p) }}
	app := fiber.New(fiber.Config{ErrorHandler: portalErrorHandler})
	app.Use(func(c fiber.Ctx) error {
		c.Locals(LocalsAuthMethod, AuthMethodSession)
		c.Locals("user_id", uuid.New())
		c.Locals(LocalsPortalLoader, PortalDirectory(w.dir))
		return c.Next()
	})
	machineOnly := apischema.Properties{"machine_id": {Type: apischema.String, Format: "uuid", Source: apischema.SourcePath}}
	props := apischema.Properties{
		"machine_id": {Type: apischema.String, Format: "uuid", Source: apischema.SourcePath},
		"backup_id":  {Type: apischema.String, Format: "uuid", Source: apischema.SourcePath},
	}
	schedule := apischema.Properties{
		"machine_id": machineOnly["machine_id"],
		"schedule":   {Type: apischema.String, Optional: true, Enum: []string{"off", "daily", "weekly"}},
		"weekday":    {Type: apischema.Integer, Optional: true, Default: 0, Minimum: apischema.Ptr(0.0), Maximum: apischema.Ptr(6.0)},
		"hour":       {Type: apischema.Integer, Optional: true, Default: 0, Minimum: apischema.Ptr(0.0), Maximum: apischema.Ptr(23.0)},
	}
	path := "/portal/machines/:machine_id"
	create := apischema.Properties{"machine_id": machineOnly["machine_id"], "accept_stopped": {Type: apischema.Boolean, Optional: true}}
	app.Post(path+"/backups", RequirePortalPermission(portal.BackupCreate), withRequestParams(t, create, []string{"machine_id"}, h.Create))
	app.Delete(path+"/backups/:backup_id", RequirePortalPermission(portal.BackupDelete), withRequestParams(t, props, []string{"machine_id", "backup_id"}, h.Delete))
	app.Get(path+"/backup-schedule", RequirePortalPermission(portal.BackupRead), withRequestParams(t, schedule, []string{"machine_id"}, h.GetSchedule))
	app.Put(path+"/backup-schedule", RequirePortalPermission(portal.BackupCreate), withRequestParams(t, schedule, []string{"machine_id"}, h.PutSchedule))
	lh := &PortalBackupHandler{q: &w.store.fakeBackupStore, eng: w.eng}
	app.Get(path+"/backups", RequirePortalPermission(portal.BackupRead), withRequestParams(t, machineOnly, []string{"machine_id"}, lh.List))
	w.app = app
	return w
}

func (w *madeWorld) call(t *testing.T, method, suffix, body string) (int, map[string]any, string) {
	t.Helper()
	req := httptest.NewRequest(method, "/portal/machines/"+w.id.String()+suffix, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := w.app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	for _, leak := range restoreLeaks {
		if strings.Contains(string(raw), leak) {
			t.Errorf("%s %s answered %q: carries %q", method, suffix, raw, leak)
		}
	}
	return resp.StatusCode, out, string(raw)
}

// Back up now and the delete: every refusal is one of the fixed codes (never a word of the backend), the
// engine's reason goes to the staff audit row unless the engine already audited it, and a person's task
// is recorded through TrackTask.
func TestPortalBackupMadeRoutes(t *testing.T) {
	t.Parallel()
	refusal := func(code, reason string, audited bool) error {
		return &portalbackup.Refusal{Code: code, Reason: reason, Audited: audited}
	}
	tests := []struct {
		name    string
		method  string
		suffix  string // after /portal/machines/:id; {b} is the fixture's backup id
		body    string
		edit    func(w *madeWorld)
		status  int
		slug    string
		audit   string // the staff audit row's action, "" for none
		started bool   // the engine was asked
		tracked string // the audit action TrackTask got
	}{
		{name: "back up now", method: "POST", suffix: "/backups", status: 202, started: true, tracked: "backup_created"},
		{name: "back up a container now", method: "POST", suffix: "/backups", status: 202, started: true, tracked: "backup_created",
			edit: func(w *madeWorld) { w.m.Row.GuestType, w.m.VM.Type = "lxc", "lxc" }},
		{name: "a container that must be stopped first", method: "POST", suffix: "/backups", status: 409, slug: "stop_first", audit: "portal_backup_refused", started: true,
			edit: func(w *madeWorld) {
				w.eng.startErr = refusal(portalbackup.CodeStopFirst, "no_snapshot_support", false)
			}},
		{name: "a machine that is backed up while it is off: a question, nothing to audit", method: "POST", suffix: "/backups", status: 409, slug: "stopped_backup", started: true,
			edit: func(w *madeWorld) { w.eng.startErr = refusal(portalbackup.CodeStoppedBackup, "not_accepted", true) }},
		{name: "the yes to it", method: "POST", suffix: "/backups", body: `{"accept_stopped":true}`, status: 202, started: true, tracked: "backup_created"},
		{name: "the machine already has one running", method: "POST", suffix: "/backups", status: 409, slug: "backup_running", audit: "portal_backup_refused", started: true,
			edit: func(w *madeWorld) { w.eng.startErr = refusal(portalbackup.CodeBackupRunning, "backup_open", false) }},
		{name: "backups are off", method: "POST", suffix: "/backups", status: 409, slug: "backups_off", audit: "portal_backup_refused", started: true,
			edit: func(w *madeWorld) { w.eng.startErr = refusal(portalbackup.CodeBackupsOff, "no_target", false) }},
		{name: "today's backups are used", method: "POST", suffix: "/backups", status: 429, slug: "too_many_backups", audit: "portal_backup_refused", started: true,
			edit: func(w *madeWorld) { w.eng.startErr = refusal(portalbackup.CodeTooManyBackups, "manual_cap", false) }},
		{name: "the cluster is busy", method: "POST", suffix: "/backups", status: 429, slug: "backups_busy", audit: "portal_backup_refused", started: true,
			edit: func(w *madeWorld) {
				w.eng.startErr = refusal(portalbackup.CodeBackupsBusy, "cluster_concurrency", false)
			}},
		{name: "a restore is open", method: "POST", suffix: "/backups", status: 409, slug: "restore_running", audit: "portal_backup_refused", started: true,
			edit: func(w *madeWorld) { w.eng.startErr = refusal(portalbackup.CodeRestoreRunning, "restore_open", false) }},
		{name: "a failed restore waits for the provider", method: "POST", suffix: "/backups", status: 409, slug: "needs_provider", audit: "portal_backup_refused", started: true,
			edit: func(w *madeWorld) {
				w.eng.startErr = refusal(portalbackup.CodeNeedsProvider, "restore_needs_attention", false)
			}},
		{name: "proxmox said no: audited by the engine already", method: "POST", suffix: "/backups", status: 409, slug: "backups_unavailable_now", started: true,
			edit: func(w *madeWorld) {
				w.eng.startErr = refusal(portalbackup.CodeUnavailableNow, "proxmox_refused 192.0.2.5 store01", true)
			}},
		{name: "an engine failure is the fixed 503", method: "POST", suffix: "/backups", status: 503, slug: "check_failed", started: true,
			edit: func(w *madeWorld) { w.eng.startErr = errors.New("pq: connection to 192.0.2.5 store01 refused") }},
		{name: "a member without the permission", method: "POST", suffix: "/backups", status: 403,
			edit: func(w *madeWorld) { w.m.Row.IsOwner, w.m.Row.MemberPermissions = false, []string{"backup.read"} }},
		{name: "a suspended machine", method: "POST", suffix: "/backups", status: 409, slug: "machine_suspended",
			edit: func(w *madeWorld) { w.m.Row.SuspendedAt = pgtype.Timestamptz{Time: t0Made, Valid: true} }},

		{name: "delete", method: "DELETE", suffix: "/backups/{b}", status: 202, tracked: "backup_deleted"},
		{name: "delete a backup that is not listed", method: "DELETE", suffix: "/backups/" + uuid.NewString(), status: 404, slug: "backup_not_found"},
		{name: "delete a provider's backup", method: "DELETE", suffix: "/backups/{b}", status: 409, slug: "not_portal_backup", audit: "portal_backup_refused",
			edit: func(w *madeWorld) { w.eng.rowFound = false }},
		{name: "delete one that is being deleted", method: "DELETE", suffix: "/backups/{b}", status: 409, slug: "backup_deleting", audit: "portal_backup_refused",
			edit: func(w *madeWorld) { w.eng.rowState = "deleting" }},
		{name: "delete one made a moment ago, not settled yet", method: "DELETE", suffix: "/backups/{b}", status: 409, slug: "backup_running", audit: "portal_backup_refused",
			edit: func(w *madeWorld) { w.eng.rowState = "running" }},
		{name: "delete one the provider protected", method: "DELETE", suffix: "/backups/{b}", status: 409, slug: "backup_protected", audit: "portal_backup_refused",
			edit: func(w *madeWorld) { w.eng.deleteErr = refusal(portalbackup.CodeBackupProtected, "protected", false) }},
		{name: "delete while a restore is open", method: "DELETE", suffix: "/backups/{b}", status: 409, slug: "restore_running", audit: "portal_backup_refused",
			edit: func(w *madeWorld) { w.eng.deleteErr = refusal(portalbackup.CodeRestoreRunning, "restore_open", false) }},
		{name: "a member who may not delete", method: "DELETE", suffix: "/backups/{b}", status: 403,
			edit: func(w *madeWorld) {
				w.m.Row.IsOwner, w.m.Row.MemberPermissions = false, []string{"backup.read", "backup.create"}
			}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newMadeWorld(t)
			if tc.edit != nil {
				tc.edit(w)
			}
			status, out, raw := w.call(t, tc.method, strings.ReplaceAll(tc.suffix, "{b}", w.fact.String()), tc.body)
			if status != tc.status || (tc.slug != "" && out["slug"] != tc.slug) {
				t.Fatalf("answer %d %s, want %d %q", status, raw, tc.status, tc.slug)
			}
			if got := firstWord(w.audits); got != tc.audit {
				t.Errorf("audit %v, want %q", w.audits, tc.audit)
			}
			if tc.audit != "" && !strings.Contains(w.audits[0], `"via":"portal"`) {
				t.Errorf("the refusal row names no portal: %v", w.audits)
			}
			if tc.tracked != "" {
				if len(w.tracked) != 1 || w.tracked[0].Action != tc.tracked || w.tracked[0].ResourceType != guestKind(w.m.Row.GuestType) || w.tracked[0].Extra["via"] != "portal" {
					t.Errorf("tracked %+v", w.tracked)
				}
			} else if len(w.tracked) != 0 {
				t.Errorf("tracked %+v", w.tracked)
			}
			if tc.method == "DELETE" && status == 202 && (len(w.eng.deletes) != 1 || w.eng.found[0] != "store-sentinel||"+restoreVolid || out["state"] != "deleting") {
				t.Errorf("delete asked %v found %v: %s", w.eng.deletes, w.eng.found, raw)
			}
			if tc.method == "POST" && status == 202 {
				b, _ := out["backup"].(map[string]any)
				if b["state"] != "running" || b["started_at"] != w.now.Format(time.RFC3339) || len(w.eng.starts) != 1 || w.eng.starts[0].Actor.System || w.eng.starts[0].DueAt != nil ||
					w.eng.starts[0].AcceptStopped != (tc.body != "") {
					t.Errorf("started %v: %s", w.eng.starts, raw)
				}
			}
		})
	}
}

var t0Made = time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

func firstWord(rows []string) string {
	if len(rows) == 0 {
		return ""
	}
	w, _, _ := strings.Cut(rows[0], " ")
	return w
}

// The schedule: GET answers the stored shape, PUT saves a first run after now at the machine's own minute
// (off clears it), turning it on while backups are off is refused, and the change is audited.
func TestPortalBackupSchedule(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		body     string
		edit     func(w *madeWorld)
		status   int
		slug     string
		next     string // the saved next run, "" for none
		schedule string
	}{
		{name: "daily", body: `{"schedule":"daily","hour":3}`, status: 200, next: "2026-12-20T03:", schedule: "daily"},
		{name: "weekly", body: `{"schedule":"weekly","weekday":1,"hour":3}`, status: 200, next: "2026-12-21T03:", schedule: "weekly"},
		{name: "off", body: `{"schedule":"off"}`, status: 200, schedule: ""},
		{name: "on while the provider offers no backups", body: `{"schedule":"daily","hour":3}`, status: 409, slug: "backups_off",
			edit: func(w *madeWorld) { w.store.target = "" }},
		{name: "on while the target is not on the guest's node", body: `{"schedule":"daily","hour":3}`, status: 409, slug: "backups_off",
			edit: func(w *madeWorld) { w.store.targetNode = uuid.New() }},
		{name: "on while the limit is zero", body: `{"schedule":"daily","hour":3}`, status: 409, slug: "backups_off",
			edit: func(w *madeWorld) { w.store.state.BackupLimit = 0 }},
		{name: "off while the provider offers none is allowed", body: `{"schedule":"off"}`, status: 200, schedule: "",
			edit: func(w *madeWorld) { w.store.target = "" }},
		{name: "on for a container that must be stopped", body: `{"schedule":"daily","hour":3}`, status: 409, slug: "no_live_backups",
			edit: func(w *madeWorld) { w.eng.scheduleErr = &portalbackup.Refusal{Code: portalbackup.CodeNoLiveBackups} }},
		{name: "off for one", body: `{"schedule":"off"}`, status: 200,
			edit: func(w *madeWorld) { w.eng.scheduleErr = &portalbackup.Refusal{Code: portalbackup.CodeNoLiveBackups} }},
		{name: "an hour out of range", body: `{"schedule":"daily","hour":24}`, status: 400},
		{name: "a schedule that is not one", body: `{"schedule":"hourly"}`, status: 400},
		{name: "a viewer may not change it", body: `{"schedule":"daily","hour":3}`, status: 403,
			edit: func(w *madeWorld) { w.m.Row.IsOwner, w.m.Row.MemberPermissions = false, []string{"backup.read"} }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newMadeWorld(t)
			if tc.edit != nil {
				tc.edit(w)
			}
			status, out, raw := w.call(t, "PUT", "/backup-schedule", tc.body)
			if status != tc.status || (tc.slug != "" && out["slug"] != tc.slug) {
				t.Fatalf("answer %d %s, want %d %q", status, raw, tc.status, tc.slug)
			}
			if status != 200 {
				if len(w.store.schedule) != 0 {
					t.Errorf("a refused change saved %+v", w.store.schedule)
				}
				return
			}
			saved := w.store.schedule[0]
			if saved.Schedule != tc.schedule || saved.NextAt.Valid != (tc.next != "") ||
				tc.next != "" && !strings.HasPrefix(saved.NextAt.Time.UTC().Format(time.RFC3339), tc.next) {
				t.Errorf("saved %+v, want %q next %q", saved, tc.schedule, tc.next)
			}
			if tc.next != "" && (saved.NextAt.Time.Minute() != portalbackup.ScheduleMinute(w.id) || out["minute"] != float64(portalbackup.ScheduleMinute(w.id))) {
				t.Errorf("the run is not at the machine's own minute: %v %s", saved.NextAt.Time, raw)
			}
			if firstWord(w.audits) != "portal_backup_schedule_update" || !strings.Contains(w.audits[0], `"via":"portal"`) {
				t.Errorf("audit %v", w.audits)
			}
		})
	}
	w := newMadeWorld(t)
	w.store.state.BackupSchedule, w.store.state.BackupHour = "daily", 3
	w.store.state.BackupNextAt = pgtype.Timestamptz{Time: w.now.Add(time.Hour), Valid: true}
	if status, out, raw := w.call(t, "GET", "/backup-schedule", ``); status != 200 || out["schedule"] != "daily" || out["hour"] != float64(3) || out["next_at"] != w.now.Add(time.Hour).Format(time.RFC3339) {
		t.Errorf("GET = %d %s", status, raw)
	}
}

// The listing marks each backup's origin and its delete under way, and summarizes the machine's own.
func TestPortalBackupListOwnBackups(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		edit      func(w *madeWorld)
		origin    string
		status    string
		available bool
		held      bool
	}{
		{name: "made by the caller", origin: "you", status: "available", available: true,
			edit: func(w *madeWorld) {
				w.eng.marks = map[portalbackup.MarkKey]portalbackup.Mark{{Storage: "store-sentinel", Volid: restoreVolid}: {Origin: portalbackup.OriginYou}}
			}},
		{name: "being deleted", origin: "schedule", status: "deleting", available: true,
			edit: func(w *madeWorld) {
				w.eng.marks = map[portalbackup.MarkKey]portalbackup.Mark{{Storage: "store-sentinel", Volid: restoreVolid}: {Origin: portalbackup.OriginSchedule, Deleting: true}}
			}},
		{name: "the provider's", origin: "provider", status: "available", available: true},
		{name: "held after a restore", origin: "provider", status: "available", available: true, held: true,
			edit: func(w *madeWorld) { w.m.Row.RestoreAttentionAt = pgtype.Timestamptz{Time: t0Made, Valid: true} }},
		{name: "no target: not available", origin: "provider", status: "available", edit: func(w *madeWorld) { w.store.target = "" }},
		{name: "limit zero: not available", origin: "provider", status: "available", edit: func(w *madeWorld) { w.m.Row.BackupLimit = 0 }},
		{name: "a target not on the guest's node: not available", origin: "provider", status: "available", edit: func(w *madeWorld) { w.store.targetNode = uuid.New() }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newMadeWorld(t)
			w.eng.summary = portalbackup.Summary{Count: 2, Limit: 3, LeftToday: 1, Running: &portalbackup.Running{StartedAt: w.now, Scheduled: true},
				LastFailure: &portalbackup.Failure{At: t0Made, Scheduled: true}}
			if tc.edit != nil {
				tc.edit(w)
			}
			status, out, raw := w.call(t, "GET", "/backups", ``)
			if status != 200 {
				t.Fatalf("answer %d %s", status, raw)
			}
			b, _ := out["backups"].([]any)
			first, _ := b[0].(map[string]any)
			own, _ := out["own_backups"].(map[string]any)
			run, _ := own["running"].(map[string]any)
			if failed, _ := own["last_failure"].(map[string]any); failed["at"] != t0Made.Format(time.RFC3339) || failed["scheduled"] != true {
				t.Errorf("last_failure in %s", raw)
			}
			if first["origin"] != tc.origin || first["status"] != tc.status || own["available"] != tc.available || own["held"] != tc.held || own["count"] != float64(2) ||
				own["limit"] != float64(3) || own["left_today"] != float64(1) || run["scheduled"] != true || run["started_at"] != w.now.Format(time.RFC3339) {
				t.Errorf("answer %s", raw)
			}
		})
	}
}
