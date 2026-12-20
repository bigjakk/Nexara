package handlers

import (
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/portal"
	"github.com/bigjakk/nexara/internal/portal/portaltest"
)

type fakeBackupStore struct {
	scope    db.GetPortalMachineBackupScopeRow
	chosen   []string
	archives []db.ListPortalBackupArchiveCandidatesRow
	facts    []db.BackupFact
	today    int32 // restores of the machine that reached running in the last day

	// The customer-made backups' side: the machine's schedule row, the target storage ("" for none)
	// and the node it is on, and what the schedule's PUT saved.
	state      db.GetPortalMachineBackupStateRow
	target     string
	targetNode uuid.UUID
	schedule   []db.SetPortalMachineBackupScheduleParams
}

func (f *fakeBackupStore) GetPortalMachineBackupState(context.Context, uuid.UUID) (db.GetPortalMachineBackupStateRow, error) {
	return f.state, nil
}

func (f *fakeBackupStore) GetLivePortalBackupTarget(_ context.Context, a db.GetLivePortalBackupTargetParams) (string, error) {
	if f.target == "" || a.NodeID != f.targetNode {
		return "", pgx.ErrNoRows
	}
	return f.target, nil
}

func (f *fakeBackupStore) SetPortalMachineBackupSchedule(_ context.Context, a db.SetPortalMachineBackupScheduleParams) (int64, error) {
	f.schedule = append(f.schedule, a)
	return 1, nil
}

func (f *fakeBackupStore) CountPortalRestoresToday(context.Context, uuid.UUID) (int32, error) {
	return f.today, nil
}

func (f *fakeBackupStore) GetPortalMachineBackupScope(context.Context, uuid.UUID) (db.GetPortalMachineBackupScopeRow, error) {
	return f.scope, nil
}
func (f *fakeBackupStore) ListChosenPortalBackupStorages(context.Context, uuid.UUID) ([]string, error) {
	return f.chosen, nil
}
func (f *fakeBackupStore) GetNode(_ context.Context, id uuid.UUID) (db.Node, error) {
	return db.Node{ID: id, Name: "pve-01"}, nil
}
func (f *fakeBackupStore) ListPortalBackupArchiveCandidates(context.Context, db.ListPortalBackupArchiveCandidatesParams) ([]db.ListPortalBackupArchiveCandidatesRow, error) {
	return f.archives, nil
}
func (f *fakeBackupStore) ListPortalBackupPBSCandidates(context.Context, db.ListPortalBackupPBSCandidatesParams) ([]db.ListPortalBackupPBSCandidatesRow, error) {
	return nil, nil
}
func (f *fakeBackupStore) ListBackupFactsByVolids(context.Context, db.ListBackupFactsByVolidsParams) ([]db.BackupFact, error) {
	return f.facts, nil
}

// One wiring test: the route reads the inventories and facts through the shared code and answers
// the portal shape only, whatever the backend holds.
func TestPortalBackupList(t *testing.T) {
	t.Parallel()
	taken := time.Date(2026, 12, 10, 3, 0, 0, 0, time.UTC)
	const volid = "store-sentinel:backup/vzdump-qemu-987654321-x.vma.zst"
	factID := uuid.New()
	tests := []struct {
		name     string
		edit     func(*portaltest.Machine, *fakeBackupStore)
		status   int
		backups  int
		checking int
		extra    string
		today    int32 // restores of the day already used
		restore  bool  // the machine has an open restore
	}{
		{name: "an eligible backup is listed", status: 200, backups: 1},
		{name: "a backup without facts is only counted", status: 200, checking: 1,
			edit: func(_ *portaltest.Machine, s *fakeBackupStore) { s.facts = nil }},
		{name: "a record without a uid asks the provider", status: 200, extra: "ask_provider",
			edit: func(_ *portaltest.Machine, s *fakeBackupStore) { s.scope.PveUid = "" }},
		{name: "another machine's backup is not listed", status: 200,
			edit: func(_ *portaltest.Machine, s *fakeBackupStore) { s.facts[0].Uid = "bbbbbbbbbbbbbbbbbbbb" }},
		{name: "no chosen storage lists nothing", status: 200,
			edit: func(_ *portaltest.Machine, s *fakeBackupStore) { s.chosen = nil }},
		{name: "restores left and the open restore are shown", status: 200, backups: 1, today: 2, restore: true,
			edit: func(m *portaltest.Machine, _ *fakeBackupStore) {
				m.Restore = &db.GetPortalRestoreStateRow{State: "running", IsOpen: true, CreatedAt: taken, BackupTime: taken.Add(-time.Hour)}
			}},
		{name: "a machine past its day shows none left", status: 200, backups: 1, today: 5},
		{name: "an unavailable machine is refused as the snapshot list does", status: 409,
			edit: func(m *portaltest.Machine, _ *fakeBackupStore) { m.VM = nil }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := &portaltest.Directory{On: true}
			id, m := dir.Add()
			m.VM.NodeID = portaltest.NodeID
			s := &fakeBackupStore{
				scope:  db.GetPortalMachineBackupScopeRow{ClusterID: portaltest.ClusterID, Vmid: portaltest.Vmid, GuestType: "qemu", PveUid: "uid-1", TenureStartedAt: taken.Add(-time.Hour)},
				chosen: []string{"store-sentinel"},
				archives: []db.ListPortalBackupArchiveCandidatesRow{{Vmid: portaltest.Vmid, Storage: "store-sentinel", Node: "", Volid: volid,
					GuestType: "qemu", Size: 4096, Ctime: taken.Unix()}},
				facts: []db.BackupFact{{ID: factID, Volid: volid, Ctime: taken.Unix(), Size: 4096, State: portal.FactsOK, Uid: "uid-1", GuestType: "qemu"}},
			}
			s.today = tt.today
			if tt.edit != nil {
				tt.edit(m, s)
			}
			h := &PortalBackupHandler{q: s}
			app := fiber.New(fiber.Config{ErrorHandler: portalErrorHandler})
			app.Use(func(c fiber.Ctx) error {
				c.Locals(LocalsAuthMethod, AuthMethodSession)
				c.Locals("user_id", uuid.New())
				c.Locals(LocalsPortalLoader, PortalDirectory(dir))
				return c.Next()
			})
			props := apischema.Properties{"machine_id": {Type: apischema.String, Format: "uuid", Source: apischema.SourcePath}}
			app.Get("/portal/machines/:machine_id/backups", RequirePortalPermission(portal.BackupRead),
				withRequestParams(t, props, []string{"machine_id"}, h.List))
			resp, err := app.Test(httptest.NewRequest("GET", "/portal/machines/"+id.String()+"/backups", nil))
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode != tt.status {
				t.Fatalf("status = %d, want %d: %s", resp.StatusCode, tt.status, raw)
			}
			if tt.status != 200 {
				return
			}
			var out struct {
				Backups []struct {
					ID     uuid.UUID `json:"id"`
					Time   string    `json:"time"`
					Size   int64     `json:"size"`
					Status string    `json:"status"`
				} `json:"backups"`
				Checking    int            `json:"checking_count"`
				Unavailable string         `json:"unavailable"`
				Left        *int           `json:"restores_left_today"`
				Restore     map[string]any `json:"restore"`
			}
			if err := json.Unmarshal(raw, &out); err != nil {
				t.Fatal(err)
			}
			if len(out.Backups) != tt.backups || out.Checking != tt.checking || out.Unavailable != tt.extra {
				t.Fatalf("answer = %s", raw)
			}
			if want := max(0, 3-int(tt.today)); out.Left == nil || *out.Left != want || (out.Restore != nil) != tt.restore {
				t.Errorf("restores_left_today = %v, restore = %v; want %d and present %v: %s", out.Left, out.Restore, want, tt.restore, raw)
			}
			if tt.restore && (out.Restore["state"] != "running" || out.Restore["started_at"] != taken.Format(time.RFC3339)) {
				t.Errorf("restore = %v", out.Restore)
			}
			if tt.backups == 1 && (out.Backups[0].ID != factID || out.Backups[0].Size != 4096 || out.Backups[0].Status != "available" ||
				out.Backups[0].Time != taken.Format(time.RFC3339)) {
				t.Errorf("backup = %+v", out.Backups[0])
			}
			for _, leak := range []string{"sentinel", "pve-01", "vzdump", "uid-1"} {
				if strings.Contains(string(raw), leak) {
					t.Errorf("the answer carries %q: %s", leak, raw)
				}
			}
		})
	}
}
