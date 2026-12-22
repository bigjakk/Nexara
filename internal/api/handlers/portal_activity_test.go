package handlers

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/auth"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/portal"
	"github.com/bigjakk/nexara/internal/portal/portaltest"
)

var activityT = time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)

// Each kind of row in the portal's words: the action, the outcome (a failed attempt, a task's
// own verdict), the actor as the caller sees them, and the subject. A row outside the
// vocabulary is dropped.
func TestPortalActivityEventOf(t *testing.T) {
	t.Parallel()
	caller, other := uuid.New(), uuid.New()
	user := func(id uuid.UUID) pgtype.UUID { return pgtype.UUID{Bytes: id, Valid: true} }
	tests := []struct {
		name    string
		row     db.ListPortalActivityRow
		action  string
		outcome string
		actor   string
		email   string
		subject string
		dropped bool
	}{
		{"own start", db.ListPortalActivityRow{Kind: "audit", Action: "start", UserID: user(caller), ViaPortal: true}, "power.start", "ok", "you", "", "", false},
		{"a member's shutdown task failed", db.ListPortalActivityRow{Kind: "audit", Action: "shutdown", UserID: user(other), ViaPortal: true,
			ActorEmail: "Bob@Example.com", TaskStatus: "failed"}, "power.shutdown", "failed", "member", "bob@example.com", "", false},
		{"an admin-side row by a member's account is the provider's", db.ListPortalActivityRow{Kind: "audit", Action: "reboot", UserID: user(other),
			ActorEmail: "staff@example.com", TaskStatus: "running"}, "power.reboot", "running", "provider", "", "", false},
		{"an admin-side row by the caller's own account is the provider's", db.ListPortalActivityRow{Kind: "audit", Action: "reset", UserID: user(caller)},
			"power.reset", "ok", "provider", "", "", false},
		{"Proxmox's own stop is the provider's", db.ListPortalActivityRow{Kind: "audit", Action: "stop", UserID: user(other), Native: true},
			"power.stop", "ok", "provider", "", "", false},
		{"a person who left still reads as a member", db.ListPortalActivityRow{Kind: "audit", Action: "portal_member_leave", UserID: user(other), ViaPortal: true,
			ActorEmail: "gone@example.com"}, "person.leave", "ok", "member", "gone@example.com", "", false},
		{"a non-ASCII address keeps its case", db.ListPortalActivityRow{Kind: "audit", Action: "start", UserID: user(other), ViaPortal: true,
			ActorEmail: "Jos\u00e9@Example.com"}, "power.start", "ok", "member", "Jos\u00e9@Example.com", "", false},
		{"no account is the system", db.ListPortalActivityRow{Kind: "audit", Action: "stop"}, "power.stop", "ok", "system", "", "", false},
		{"a refused power request", db.ListPortalActivityRow{Kind: "audit", Action: "stop_failed", UserID: user(caller), ViaPortal: true, RecordedOutcome: "refused"},
			"power.stop", "failed", "you", "", "", false},
		{"console", db.ListPortalActivityRow{Kind: "audit", Action: "console_token_mint", UserID: user(caller), ViaPortal: true}, "console.open", "ok", "you", "", "", false},
		{"snapshot names the snapshot", db.ListPortalActivityRow{Kind: "audit", Action: "snapshot_rollback", UserID: user(caller), ViaPortal: true,
			SnapName: "portal-20261216-0412", TaskStatus: "completed"}, "snapshot.rollback", "ok", "you", "", "portal-20261216-0412", false},
		{"a refused snapshot", db.ListPortalActivityRow{Kind: "audit", Action: "snapshot_delete_failed", UserID: user(caller), ViaPortal: true, SnapName: "s1"},
			"snapshot.delete", "failed", "you", "", "s1", false},
		{"a portal restore names its backup's time", db.ListPortalActivityRow{Kind: "audit", Action: "backup_restored", UserID: user(caller), ViaPortal: true,
			BackupTime: "2026-12-18T01:00:04Z", TaskStatus: "completed", RestoreState: "done", RestoreOutcome: "restored"}, "backup.restore", "ok", "you", "", "2026-12-18T01:00:04Z", false},
		{"a portal restore whose task succeeded but whose settings were not put back failed", db.ListPortalActivityRow{Kind: "audit", Action: "backup_restored", UserID: user(caller),
			ViaPortal: true, TaskStatus: "completed", RestoreState: "failed", RestoreOutcome: "finalize_failed"}, "backup.restore", "failed", "you", "", "", false},
		{"a portal restore still finishing is running though its task ended", db.ListPortalActivityRow{Kind: "audit", Action: "backup_restored", UserID: user(caller),
			ViaPortal: true, TaskStatus: "completed", RestoreState: "finalizing"}, "backup.restore", "running", "you", "", "", false},
		{"a refused portal restore", db.ListPortalActivityRow{Kind: "audit", Action: "backup_restored_failed", UserID: user(caller), ViaPortal: true,
			RecordedOutcome: "refused", BackupTime: "2026-12-18T01:00:04Z"}, "backup.restore", "failed", "you", "", "2026-12-18T01:00:04Z", false},
		{"a staff restore is the provider's and has no time", db.ListPortalActivityRow{Kind: "audit", Action: "backup_restored", UserID: user(other), TaskStatus: "completed"},
			"backup.restore", "ok", "provider", "", "", false},
		{"a backup made by a person of the machine", db.ListPortalActivityRow{Kind: "audit", Action: "backup_created", UserID: user(other), ViaPortal: true,
			ActorEmail: "dave@example.com", TaskStatus: "completed"}, "backup.create", "ok", "member", "dave@example.com", "", false},
		{"a scheduled backup is the system's, never an address", db.ListPortalActivityRow{Kind: "audit", Action: "backup_created", UserID: user(auth.SystemUserID), ViaPortal: true,
			ActorEmail: "system@nexara.local"}, "backup.create", "ok", "system", "", "", false},
		{"a backup that did not start", db.ListPortalActivityRow{Kind: "audit", Action: "backup_created_failed", UserID: user(caller), ViaPortal: true, RecordedOutcome: "refused"},
			"backup.create", "failed", "you", "", "", false},
		{"a delete names the backup's time", db.ListPortalActivityRow{Kind: "audit", Action: "backup_deleted", UserID: user(auth.SystemUserID), ViaPortal: true,
			BackupTime: "2026-12-18T01:00:04Z", TaskStatus: "completed"}, "backup.delete", "ok", "system", "", "2026-12-18T01:00:04Z", false},
		{"a failed delete", db.ListPortalActivityRow{Kind: "audit", Action: "backup_deleted_failed", UserID: user(caller), ViaPortal: true, BackupTime: "2026-12-18T01:00:04Z"},
			"backup.delete", "failed", "you", "", "2026-12-18T01:00:04Z", false},
		{"a skipped run names the time it was due", db.ListPortalActivityRow{Kind: "audit", Action: "backup_skipped", UserID: user(auth.SystemUserID), ViaPortal: true,
			BackupTime: "2026-12-19T03:07:00Z"}, "backup.skip", "ok", "system", "", "2026-12-19T03:07:00Z", false},
		{"password", db.ListPortalActivityRow{Kind: "audit", Action: "portal_password_reset_failed", UserID: user(caller), ViaPortal: true}, "password.reset", "failed", "you", "", "", false},
		{"an admin password reset is the provider's", db.ListPortalActivityRow{Kind: "audit", Action: "agent_set_user_password", UserID: user(other)},
			"password.reset", "ok", "provider", "", "", false},
		{"a person added names the address", db.ListPortalActivityRow{Kind: "audit", Action: "portal_member_add", UserID: user(caller), ViaPortal: true,
			TargetEmail: "Carol@example.com"}, "person.add", "ok", "you", "", "carol@example.com", false},
		{"a status change no task explains", db.ListPortalActivityRow{Kind: "status", Action: "suspended"}, "state.paused", "ok", "system", "", "", false},
		{"a status that is not a state", db.ListPortalActivityRow{Kind: "status", Action: "unknown"}, "", "", "", "", "", true},
		{"a migration is backend", db.ListPortalActivityRow{Kind: "audit", Action: "migrate", UserID: user(caller)}, "", "", "", "", "", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tc.row.At = activityT
			ev, ok := portalActivityEventOf(tc.row, caller)
			if ok == tc.dropped {
				t.Fatalf("kept = %v, want %v", ok, !tc.dropped)
			}
			if tc.dropped {
				return
			}
			email, subject := "", ""
			if ev.ActorEmail != nil {
				email = *ev.ActorEmail
			}
			if ev.Subject != nil {
				subject = *ev.Subject
			}
			if ev.Action != tc.action || ev.Outcome != tc.outcome || ev.Actor != tc.actor || email != tc.email || subject != tc.subject || !ev.Time.Equal(activityT) {
				t.Errorf("= %+v (email %q, subject %q), want %s %s %s %q %q", ev, email, subject, tc.action, tc.outcome, tc.actor, tc.email, tc.subject)
			}
		})
	}
}

// The feed starts at the later of the guest's lifecycle cutoff and the owner's tenure.
func TestPortalActivityStart(t *testing.T) {
	t.Parallel()
	tenure := activityT
	birth := func(at time.Time) []db.ListGuestLifecycleEventsRow {
		return []db.ListGuestLifecycleEventsRow{{CreatedAt: at, TaskStatus: "completed"}}
	}
	tests := []struct {
		name      string
		events    []db.ListGuestLifecycleEventsRow
		want      time.Time
		inclusive bool
	}{
		{"no lifecycle events: the tenure", nil, tenure, false},
		{"a guest born before the tenure: the tenure", birth(tenure.Add(-time.Hour)), tenure, false},
		{"a guest born after the tenure: its birth, included", birth(tenure.Add(time.Hour)), tenure.Add(time.Hour), true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, inclusive := portalActivityStart(tc.events, tenure)
			if !got.Equal(tc.want) || inclusive != tc.inclusive {
				t.Errorf("= %v %v, want %v %v", got, inclusive, tc.want, tc.inclusive)
			}
		})
	}
}

type fakeActivityStore struct {
	rows   []db.ListPortalActivityRow
	events []db.ListGuestLifecycleEventsRow
	err    error
	got    db.ListPortalActivityParams
	vmid   int32
}

func (f *fakeActivityStore) LifecycleEvents(_ context.Context, _ uuid.UUID, vmid int32) ([]db.ListGuestLifecycleEventsRow, error) {
	f.vmid = vmid
	return f.events, f.err
}

func (f *fakeActivityStore) Feed(_ context.Context, a db.ListPortalActivityParams) ([]db.ListPortalActivityRow, error) {
	f.got = a
	return f.rows, f.err
}

func portalActivityApp(t *testing.T, f *portaltest.Directory, s PortalActivityStore) *fiber.App {
	t.Helper()
	app := fiber.New(fiber.Config{ErrorHandler: portalErrorHandler})
	app.Use(func(c fiber.Ctx) error {
		c.Locals(LocalsAuthMethod, AuthMethodSession)
		c.Locals("user_id", uuid.New())
		c.Locals(LocalsPortalLoader, PortalDirectory(f))
		return c.Next()
	})
	props := apischema.Properties{
		"machine_id": {Type: apischema.String, Format: "uuid", Source: apischema.SourcePath},
		"before":     {Type: apischema.String, Optional: true},
		"limit":      {Type: apischema.Integer, Optional: true, Default: 50, Minimum: apischema.Ptr(1.0), Maximum: apischema.Ptr(100.0)},
	}
	h := &PortalActivityHandler{store: s}
	app.Get("/portal/machines/:machine_id/activity", RequirePortalPermission(portal.ActivityRead),
		withRequestParams(t, props, []string{"machine_id"}, h.List))
	return app
}

// The route: the gate, the feed bounded by the tenure, the actions asked for (none of the
// backend's), a page of limit with a cursor, and nothing of the backend in the body.
func TestPortalActivityRoute(t *testing.T) {
	t.Parallel()
	f := &portaltest.Directory{On: true}
	id, m := f.Add()
	tenure := portaltest.T0.Add(48 * time.Hour)
	m.Row.TenureStartedAt = tenure
	rows := []db.ListPortalActivityRow{
		{Kind: "audit", ID: "a", At: activityT.Add(3 * time.Second), Action: "start"},
		{Kind: "audit", ID: "b", At: activityT.Add(2 * time.Second), Action: "migrate"}, // dropped
		{Kind: "audit", ID: "c", At: activityT.Add(time.Second), Action: "stop"},
		{Kind: "audit", ID: "d", At: activityT, Action: "reboot"},
	}
	s := &fakeActivityStore{rows: rows}
	app := portalActivityApp(t, f, s)

	status, body, raw := portalGet(t, app, "/portal/machines/"+id.String()+"/activity?limit=2&before=2026-03-05T00:00:00Z")
	if status != 200 {
		t.Fatalf("status %d (%s)", status, raw)
	}
	items, _ := body["items"].([]any)
	if len(items) != 2 || body["next_before"] != activityT.Add(time.Second).Format(time.RFC3339Nano)+"|c" {
		t.Errorf("page = %s, want 2 items and the cursor at the last", raw)
	}
	if !s.got.After.Equal(tenure) || s.got.Inclusive || s.got.RowLimit != 3 || !s.got.Before.Valid || s.vmid != portaltest.Vmid {
		t.Errorf("feed asked %+v, want after the tenure, 3 rows, a before, vmid %d", s.got, portaltest.Vmid)
	}
	if status, _, raw := portalGet(t, app, "/portal/machines/"+id.String()+"/activity?before=2026-03-05T00:00:00Z%7Cabc"); status != 200 || s.got.BeforeID.String != "abc" {
		t.Errorf("a composite cursor = %d %s, before_id %+v", status, raw, s.got.BeforeID)
	}
	// A move bounds the guest's rows at the move and leaves the machine's own on the tenure.
	moved := tenure.Add(time.Hour)
	m.Row.MovedAt = pgtype.Timestamptz{Time: moved, Valid: true}
	portalGet(t, app, "/portal/machines/"+id.String()+"/activity")
	if !s.got.After.Equal(moved) || !s.got.MachineAfter.Equal(tenure) {
		t.Errorf("after a move the feed asks after %v and %v, want %v and %v", s.got.After, s.got.MachineAfter, moved, tenure)
	}
	for _, backend := range []string{"migrate", "config", "ha_", "disk"} {
		for _, a := range append(slices.Clone(s.got.Actions), s.got.MachineActions...) {
			if strings.Contains(a, backend) {
				t.Errorf("the feed asks for the backend action %q", a)
			}
		}
	}
	for _, leak := range []string{"987654321", portaltest.Pool, portaltest.Tags, portaltest.HA, portaltest.ClusterID.String(), "upid", "node"} {
		if strings.Contains(raw, leak) {
			t.Errorf("body %s carries %q", raw, leak)
		}
	}

	if status, _, raw := portalGet(t, app, "/portal/machines/"+id.String()+"/activity?before=yesterday"); status != 422 || !strings.Contains(raw, "invalid_before") {
		t.Errorf("a bad cursor = %d %s, want 422 invalid_before", status, raw)
	}
	m.Row.IsOwner, m.Row.MemberPermissions = false, []string{string(portal.MachineRead)}
	if status, _, _ := portalGet(t, app, "/portal/machines/"+id.String()+"/activity"); status != 403 {
		t.Errorf("without activity.read = %d, want 403", status)
	}
	s.err = errors.New("db down")
	m.Row.IsOwner = true
	if status, _, _ := portalGet(t, app, "/portal/machines/"+id.String()+"/activity"); status != 503 {
		t.Errorf("a store error = %d, want 503", status)
	}
}
