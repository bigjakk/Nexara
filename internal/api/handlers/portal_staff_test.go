package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/auth"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/portal"
	"github.com/bigjakk/nexara/internal/portal/portaltest"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// staffWorld is the invite service's in-memory world (portaltest.InviteWorld) plus the guest's record
// and the staff-only queries: begin keeps a copy of the state and restores it when the transaction
// fails, as a rollback does, and record collects the audit rows the handler writes after a commit.
type staffWorld struct {
	*portaltest.InviteWorld
	caller      uuid.UUID
	vms         map[int32]db.Vm
	machine     *db.PortalMachine
	rows        []staffRecorded
	machineRows []db.ListPortalAdminMachinesRow
	scopeSeen   []uuid.UUID
	vmTypeSeq   []string // the guest's type on each read in turn, the last one repeating; empty: as stored
	ctConfig    containerState
	ctConfigErr error
	ctReads     int
	beforeTx    func() // runs as a transaction starts: a change that lands after the handler's reads
	restoreOpen bool   // an own-backup restore of the machine is open
	moving      bool   // to another cluster
	restores    []db.ListRecentPortalRestoresRow
}

type staffRecorded struct {
	cluster, machine uuid.UUID
	action           string
	details          string
}

const staffVmid = int32(100)

var staffT0 = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

func newStaffWorld() *staffWorld {
	w := &staffWorld{InviteWorld: portaltest.NewInviteWorld(), caller: uuid.New()}
	w.Cluster, w.Guest = uuid.New(), ""
	w.vms = map[int32]db.Vm{staffVmid: {ClusterID: w.Cluster, Vmid: staffVmid, Name: "VM 100", Type: "qemu", Uid: "uid-1", CreatedAt: staffT0}}
	return w
}

// handedOver puts an active record owned by owner@example.com on the guest.
func (w *staffWorld) handedOver() uuid.UUID {
	owner := w.AddUser("owner@example.com", false)
	w.Owner, w.Machine = owner, uuid.New()
	w.machine = &db.PortalMachine{
		ID: w.Machine, ClusterID: w.Cluster, Vmid: staffVmid, GuestType: "qemu", PveUid: "uid-1", GuestFirstSeen: staffT0,
		SnapshotLimit: 3, PeopleLimit: 5, CreatedAt: staffT0,
	}
	return owner
}

func (w *staffWorld) handler() *PortalStaffHandler {
	return &PortalStaffHandler{q: w, mailer: w, config: func(fiber.Ctx, db.Vm) (containerState, error) {
		w.ctReads++
		return w.ctConfig, w.ctConfigErr
	}, begin: func(_ context.Context, fn func(portalStaffTx) error) error {
		if w.beforeTx != nil {
			w.beforeTx()
		}
		restore := w.Snapshot()
		var saved *db.PortalMachine
		if w.machine != nil {
			m := *w.machine
			saved = &m
		}
		rows := w.rows
		if err := fn(w); err != nil {
			restore()
			w.machine, w.rows = saved, rows
			return err
		}
		return nil
	}, record: func(_ fiber.Ctx, cluster, machine uuid.UUID, action string, details json.RawMessage) {
		w.rows = append(w.rows, staffRecorded{cluster, machine, action, string(details)})
	}}
}

func (w *staffWorld) GetVMByClusterAndVmid(_ context.Context, a db.GetVMByClusterAndVmidParams) (db.Vm, error) {
	if vm, ok := w.vms[a.Vmid]; ok && a.ClusterID == w.Cluster {
		if len(w.vmTypeSeq) > 0 {
			vm.Type = w.vmTypeSeq[0]
			if len(w.vmTypeSeq) > 1 {
				w.vmTypeSeq = w.vmTypeSeq[1:]
			}
		}
		return vm, nil
	}
	return db.Vm{}, pgx.ErrNoRows
}

// active is the guest's record, its owner the world's (the invite sets it there).
func (w *staffWorld) active(c uuid.UUID, vmid int32) (db.PortalMachine, error) {
	if w.machine == nil || w.machine.DetachedAt.Valid || w.machine.ClusterID != c || w.machine.Vmid != vmid {
		return db.PortalMachine{}, pgx.ErrNoRows
	}
	m := *w.machine
	m.OwnerID = pgtype.UUID{Bytes: w.Owner, Valid: true}
	return m, nil
}

func (w *staffWorld) GetActivePortalMachineByGuest(_ context.Context, a db.GetActivePortalMachineByGuestParams) (db.PortalMachine, error) {
	return w.active(a.ClusterID, a.Vmid)
}

func (w *staffWorld) LockActivePortalMachineByGuest(_ context.Context, a db.LockActivePortalMachineByGuestParams) (db.PortalMachine, error) {
	return w.active(a.ClusterID, a.Vmid)
}

func (w *staffWorld) ListPortalMachineMembersForStaff(_ context.Context, _ uuid.UUID) ([]db.ListPortalMachineMembersForStaffRow, error) {
	rows := make([]db.ListPortalMachineMembersForStaffRow, 0, len(w.Members))
	for id, perms := range w.Members {
		u, _ := w.GetUserByID(context.Background(), id)
		rows = append(rows, db.ListPortalMachineMembersForStaffRow{UserID: id, Email: u.Email, DisplayName: u.DisplayName, Permissions: perms, Pending: u.PasswordHash == ""})
	}
	return rows, nil
}

func (w *staffWorld) ListPortalAdminMachines(_ context.Context, ids []uuid.UUID) ([]db.ListPortalAdminMachinesRow, error) {
	w.scopeSeen = ids
	return w.machineRows, nil
}

func (w *staffWorld) ListRecentPortalRestores(_ context.Context, a db.ListRecentPortalRestoresParams) ([]db.ListRecentPortalRestoresRow, error) {
	return w.restores[:min(len(w.restores), int(a.MaxRows))], nil
}

func (w *staffWorld) HasPendingPortalMove(context.Context, uuid.UUID) (bool, error) {
	return w.moving, nil
}
func (w *staffWorld) HasOpenPortalRestore(context.Context, uuid.UUID) (bool, error) {
	return w.restoreOpen, nil
}

func (w *staffWorld) SetPortalMachineRestoreLimit(_ context.Context, a db.SetPortalMachineRestoreLimitParams) (int64, error) {
	w.machine.RestoreLimit = a.RestoreLimit
	return 1, nil
}

func (w *staffWorld) SetPortalMachineBackupLimit(_ context.Context, a db.SetPortalMachineBackupLimitParams) (int64, error) {
	w.machine.BackupLimit = a.BackupLimit
	return 1, nil
}

func (w *staffWorld) InsertPortalMachine(_ context.Context, a db.InsertPortalMachineParams) error {
	w.machine = &db.PortalMachine{
		ID: a.ID, ClusterID: a.ClusterID, Vmid: a.Vmid, GuestType: a.GuestType, PveUid: a.PveUid, GuestFirstSeen: a.GuestFirstSeen,
		SnapshotLimit: a.SnapshotLimit, PeopleLimit: a.PeopleLimit, MemorySnapshots: a.MemorySnapshots, DeniedPermissions: a.DeniedPermissions, DisplayName: a.DisplayName, CreatedBy: a.CreatedBy,
	}
	w.Machine, w.Owner, w.Guest = a.ID, a.OwnerID.Bytes, a.DisplayName
	return nil
}

func (w *staffWorld) UpdatePortalMachineLimits(_ context.Context, a db.UpdatePortalMachineLimitsParams) (int64, error) {
	if a.SnapshotLimit.Valid {
		w.machine.SnapshotLimit = a.SnapshotLimit.Int32
	}
	if a.PeopleLimit.Valid {
		w.machine.PeopleLimit = a.PeopleLimit.Int32
	}
	if a.MemorySnapshots.Valid {
		w.machine.MemorySnapshots = a.MemorySnapshots.Bool
	}
	if a.DeniedPermissions != nil { // NULL leaves it, an empty array clears it
		w.machine.DeniedPermissions = a.DeniedPermissions
	}
	return 1, nil
}

func (w *staffWorld) RemoveAllPortalMachineMembers(context.Context, uuid.UUID) (int64, error) {
	n := int64(len(w.Members))
	w.Members = map[uuid.UUID][]string{}
	return n, nil
}

func (w *staffWorld) RemovePortalMachineMember(_ context.Context, a db.RemovePortalMachineMemberParams) (int64, error) {
	if _, ok := w.Members[a.UserID]; !ok {
		return 0, nil
	}
	delete(w.Members, a.UserID)
	return 1, nil
}

func (w *staffWorld) SuspendPortalMachine(context.Context, uuid.UUID) (int64, error) {
	w.machine.SuspendedAt = pgtype.Timestamptz{Time: staffT0, Valid: true}
	return 1, nil
}

func (w *staffWorld) ResumePortalMachine(context.Context, uuid.UUID) (int64, error) {
	w.machine.SuspendedAt = pgtype.Timestamptz{}
	return 1, nil
}

func (w *staffWorld) ConfirmPortalMachineIdentity(_ context.Context, a db.ConfirmPortalMachineIdentityParams) (int64, error) {
	w.machine.PveUid, w.machine.GuestFirstSeen, w.machine.ReviewNeededAt = a.PveUid, a.GuestFirstSeen, pgtype.Timestamptz{}
	return 1, nil
}

func (w *staffWorld) DetachPortalMachineByID(context.Context, uuid.UUID) (int64, error) {
	w.machine.DetachedAt = pgtype.Timestamptz{Time: staffT0, Valid: true}
	return 1, nil
}

func (w *staffWorld) actions() []string {
	out := make([]string, 0, len(w.rows))
	for _, r := range w.rows {
		out = append(out, r.action)
	}
	return out
}

func (w *staffWorld) sentTo() []string {
	out := make([]string, 0, len(w.Sent))
	for _, m := range w.Sent {
		out = append(out, m.To)
	}
	return out
}

// written reports whether anything reached an audit trail, in the transaction or after it.
func (w *staffWorld) written() bool { return len(w.rows) != 0 || len(w.Audits) != 0 }

// member is the id of the member the address names, and whether there is one.
func (w *staffWorld) member(email string) (uuid.UUID, bool) {
	for id := range w.Members {
		if u, _ := w.GetUserByID(context.Background(), id); u.Email == email {
			return id, true
		}
	}
	return uuid.Nil, false
}

func (w *staffWorld) ownerEmail() string {
	u, _ := w.GetUserByID(context.Background(), w.Owner)
	return u.Email
}

// staffApp mounts the staff routes behind a caller holding what perms names, with the schemas the registry declares.
func staffApp(t *testing.T, w *staffWorld, perms ...auth.ScopedPermission) *fiber.App {
	t.Helper()
	h := w.handler()
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		c.Locals("user_id", w.caller)
		c.Locals("rbac_engine", &permsEngine{perms: perms})
		return c.Next()
	})
	guest := apischema.Properties{
		"cluster_id": {Type: apischema.String, Format: "uuid", Source: apischema.SourcePath},
		"vmid":       {Type: apischema.Integer, Source: apischema.SourcePath},
	}
	user := apischema.Properties{"user_id": {Type: apischema.String, Format: "uuid", Source: apischema.SourcePath}}
	with := func(a, b apischema.Properties) apischema.Properties {
		out := apischema.Properties{}
		for k, v := range a {
			out[k] = v
		}
		for k, v := range b {
			out[k] = v
		}
		return out
	}
	body := apischema.Properties{
		"owner_email":        {Type: apischema.String, Optional: true},
		"snapshot_limit":     {Type: apischema.Integer, Optional: true},
		"people_limit":       {Type: apischema.Integer, Optional: true},
		"restore_limit":      {Type: apischema.Integer, Optional: true},
		"backup_limit":       {Type: apischema.Integer, Optional: true},
		"memory_snapshots":   {Type: apischema.Boolean, Optional: true},
		"acknowledge_risks":  {Type: apischema.Boolean, Optional: true},
		"denied_permissions": {Type: apischema.Array, Optional: true, Items: &apischema.Property{Type: apischema.String}},
	}
	gp, up := []string{"cluster_id", "vmid"}, []string{"cluster_id", "vmid", "user_id"}
	const base = "/clusters/:cluster_id/guests/:vmid/portal"
	app.Get(base, withRequestParams(t, guest, gp, h.Get))
	app.Put(base, withRequestParams(t, with(guest, body), gp, h.Put))
	app.Post(base+"/suspend", withRequestParams(t, guest, gp, h.Suspend))
	app.Post(base+"/resume", withRequestParams(t, guest, gp, h.Resume))
	confirm := with(guest, apischema.Properties{"expected_uid": {Type: apischema.String, Optional: true}, "expected_created_at": {Type: apischema.String}, "acknowledge_risks": {Type: apischema.Boolean, Optional: true}})
	app.Post(base+"/confirm-identity", withRequestParams(t, confirm, gp, h.ConfirmIdentity))
	app.Delete(base, withRequestParams(t, guest, gp, h.Detach))
	add := with(guest, apischema.Properties{
		"email": {Type: apischema.String}, "permissions": {Type: apischema.Array, Items: &apischema.Property{Type: apischema.String}},
		"expected_owner_id": {Type: apischema.String, Format: "uuid"},
		"acknowledge_risks": {Type: apischema.Boolean, Optional: true},
	})
	app.Post(base+"/users", withRequestParams(t, add, gp, h.AddPerson))
	app.Delete(base+"/users/:user_id", withRequestParams(t, with(guest, user), up, h.RemovePerson))
	app.Post(base+"/users/:user_id/resend", withRequestParams(t, with(guest, user), up, h.Resend))
	app.Post(base+"/users/:user_id/password-reset", withRequestParams(t, with(guest, user), up, h.SendPasswordReset))
	app.Get("/portal-admin/machines", withRequestParams(t, apischema.Properties{}, nil, h.Machines))
	return app
}

// permsEngine answers LoadUserPermissions with a fixed set.
type permsEngine struct {
	perms []auth.ScopedPermission
}

func (e *permsEngine) HasGlobalPermission(_ context.Context, _ uuid.UUID, action, resource string) (bool, error) {
	return slices.ContainsFunc(e.perms, func(p auth.ScopedPermission) bool {
		return p.Action == action && p.Resource == resource && p.ScopeType == "global"
	}), nil
}

func (e *permsEngine) HasPermission(_ context.Context, _ uuid.UUID, action, resource, scopeType string, scopeID uuid.UUID) (bool, error) {
	return slices.ContainsFunc(e.perms, func(p auth.ScopedPermission) bool {
		return p.Action == action && p.Resource == resource &&
			(p.ScopeType == "global" || p.ScopeType == scopeType && p.ScopeID == scopeID.String())
	}), nil
}

// staffGrants is what a staff caller holds: manage:portal and the five a handover needs on VMs,
// all global, less the one action named in missing ("manage:portal" drops the first).
func staffGrants(missing string) []auth.ScopedPermission {
	var out []auth.ScopedPermission
	for _, p := range []struct{ a, r string }{{"manage", "portal"}, {"view", "vm"}, {"execute", "vm"}, {"console", "vm"}, {"manage", "vm"}, {"delete", "vm"}} {
		if p.a+":"+p.r != missing {
			out = append(out, auth.ScopedPermission{Action: p.a, Resource: p.r, ScopeType: "global"})
		}
	}
	return out
}

func (e *permsEngine) LoadUserPermissions(context.Context, uuid.UUID) (*auth.UserPermissions, error) {
	return &auth.UserPermissions{Permissions: e.perms}, nil
}

// staffDo sends one request; "$OWNER" in the body is the machine's owner as the caller saw it.
func staffDo(t *testing.T, app *fiber.App, w *staffWorld, method, suffix, body string) (int, map[string]any) {
	t.Helper()
	body = strings.ReplaceAll(body, "$OWNER", w.Owner.String())
	req := httptest.NewRequest(method, "/clusters/"+w.Cluster.String()+"/guests/100/portal"+suffix, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return resp.StatusCode, out
}

// The handover and every change to an owner or limits: one transaction with its invite, so a
// refusal leaves nothing behind, and what is written is audited with the cluster.
func TestPortalStaffPut(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		prep       func(w *staffWorld)
		body       string
		want       int
		wantError  string
		wantDetail string // a key of details
		wantMail   string
		wantAudit  []string
		check      func(t *testing.T, w *staffWorld)
	}{
		{name: "first handover to a new address", body: `{"owner_email":"alice@example.com"}`, want: 200, wantMail: "sent",
			wantAudit: []string{"portal_handover"}, check: func(t *testing.T, w *staffWorld) {
				if w.machine == nil || w.ownerEmail() != "alice@example.com" || w.machine.DisplayName != "" || w.machine.SnapshotLimit != 3 || w.machine.PeopleLimit != 5 ||
					w.machine.PveUid != "uid-1" || !w.machine.GuestFirstSeen.Equal(staffT0) || w.machine.GuestType != "qemu" || w.machine.RestoreLimit != 3 || w.machine.BackupLimit != 3 {
					t.Errorf("record = %+v", w.machine)
				}
				if len(w.Tokens) != 1 || !slices.Equal(w.sentTo(), []string{"alice@example.com"}) {
					t.Errorf("tokens %d, mail %v; want one link sent to the new owner", len(w.Tokens), w.sentTo())
				}
			}},
		{name: "a named guest keeps its name and takes the sent limits", prep: func(w *staffWorld) {
			vm := w.vms[staffVmid]
			vm.Name = "linux01"
			w.vms[staffVmid] = vm
		}, body: `{"owner_email":"alice@example.com","snapshot_limit":7,"people_limit":2,"restore_limit":0,"memory_snapshots":true}`, want: 200, wantMail: "sent",
			check: func(t *testing.T, w *staffWorld) {
				if w.machine.DisplayName != "linux01" || w.machine.SnapshotLimit != 7 || w.machine.PeopleLimit != 2 || !w.machine.MemorySnapshots || w.machine.RestoreLimit != 0 {
					t.Errorf("record = %+v", w.machine)
				}
			}},
		{name: "a new address with invites not set up writes nothing", prep: func(w *staffWorld) { delete(w.Settings, portal.KeyPublicURL) },
			body: `{"owner_email":"alice@example.com"}`, want: 409, wantError: "invites_not_set_up", check: func(t *testing.T, w *staffWorld) {
				if w.machine != nil || len(w.Users) != 0 || len(w.rows)+len(w.Audits) != 0 || len(w.Sent) != 0 {
					t.Errorf("machine %v, users %d, audits %d, mail %d; want nothing written", w.machine, len(w.Users), len(w.rows)+len(w.Audits), len(w.Sent))
				}
			}},
		{name: "a template", prep: func(w *staffWorld) {
			vm := w.vms[staffVmid]
			vm.Template = true
			w.vms[staffVmid] = vm
		}, body: `{"owner_email":"alice@example.com"}`, want: 409, wantError: "guest_is_template", check: func(t *testing.T, w *staffWorld) {
			if w.machine != nil || len(w.rows)+len(w.Audits) != 0 {
				t.Error("a template was handed over")
			}
		}},
		{name: "a guest the cluster does not hold", prep: func(w *staffWorld) { delete(w.vms, staffVmid) },
			body: `{"owner_email":"alice@example.com"}`, want: 404},
		{name: "a first handover without an owner", body: `{"snapshot_limit":2}`, want: 422, wantError: "invalid_request", wantDetail: "owner_email"},
		{name: "a limit out of range", body: `{"owner_email":"alice@example.com","snapshot_limit":101}`, want: 422, wantError: "invalid_request", wantDetail: "snapshot_limit"},
		{name: "a people limit out of range", body: `{"owner_email":"alice@example.com","people_limit":21}`, want: 422, wantError: "invalid_request", wantDetail: "people_limit"},
		{name: "a restore limit out of range", body: `{"owner_email":"alice@example.com","restore_limit":11}`, want: 422, wantError: "invalid_request", wantDetail: "restore_limit"},
		{name: "a backup limit out of range", body: `{"owner_email":"alice@example.com","backup_limit":21}`, want: 422, wantError: "invalid_request", wantDetail: "backup_limit"},
		{name: "a backup limit alone", prep: func(w *staffWorld) { w.handedOver() }, body: `{"backup_limit":0}`, want: 200, wantMail: "none",
			wantAudit: []string{"portal_limits_update"}, check: func(t *testing.T, w *staffWorld) {
				if w.machine.BackupLimit != 0 || w.machine.SnapshotLimit != 3 || !strings.Contains(w.rows[0].details, `"backup_limit":0`) {
					t.Errorf("record %+v, audit %s", w.machine, w.rows[0].details)
				}
			}},
		{name: "an unknown permission to turn off", body: `{"owner_email":"alice@example.com","denied_permissions":["backup.fly"]}`, want: 422, wantError: "invalid_request", wantDetail: "denied_permissions"},
		{name: "a handover takes what the defaults turn off", prep: func(w *staffWorld) {
			w.Settings[portal.KeyDefaults] = json.RawMessage(`{"denied_permissions":["activity.read"]}`)
		}, body: `{"owner_email":"alice@example.com"}`, want: 200, wantMail: "sent", check: func(t *testing.T, w *staffWorld) {
			if !slices.Equal(w.machine.DeniedPermissions, []string{"activity.read"}) || !strings.Contains(w.rows[0].details, `"denied_permissions":["activity.read"]`) {
				t.Errorf("off %v, audit %s", w.machine.DeniedPermissions, w.rows[0].details)
			}
		}},
		{name: "turning backups off for a machine", prep: func(w *staffWorld) { w.handedOver() }, body: `{"denied_permissions":["backup.read"]}`, want: 200, wantMail: "none",
			wantAudit: []string{"portal_limits_update"}, check: func(t *testing.T, w *staffWorld) {
				if !slices.Equal(w.machine.DeniedPermissions, []string{"backup.read", "backup.create", "backup.restore", "backup.delete"}) || w.machine.SnapshotLimit != 3 ||
					!strings.Contains(w.rows[0].details, `"denied_permissions":["backup.read"`) {
					t.Errorf("record %+v, audit %s", w.machine, w.rows[0].details)
				}
			}},
		{name: "an empty list turns everything back on", prep: func(w *staffWorld) { w.handedOver(); w.machine.DeniedPermissions = []string{"control.console"} },
			body: `{"denied_permissions":[]}`, want: 200, wantMail: "none", wantAudit: []string{"portal_limits_update"}, check: func(t *testing.T, w *staffWorld) {
				if len(w.machine.DeniedPermissions) != 0 {
					t.Errorf("still off: %v", w.machine.DeniedPermissions)
				}
			}},
		{name: "a restore limit alone", prep: func(w *staffWorld) { w.handedOver() }, body: `{"restore_limit":9}`, want: 200, wantMail: "none",
			wantAudit: []string{"portal_limits_update"}, check: func(t *testing.T, w *staffWorld) {
				if w.machine.RestoreLimit != 9 || w.machine.SnapshotLimit != 3 || !strings.Contains(w.rows[0].details, `"restore_limit":9`) {
					t.Errorf("record %+v, audit %s", w.machine, w.rows[0].details)
				}
			}},
		{name: "a new owner while a restore is open", prep: func(w *staffWorld) {
			w.handedOver()
			w.Members[w.AddUser("bob@example.com", false)] = []string{"control.start"}
			w.restoreOpen = true
		}, body: `{"owner_email":"alice@example.com"}`, want: 409, wantError: "restore_running", check: func(t *testing.T, w *staffWorld) {
			if len(w.Members) != 1 || w.ownerEmail() != "owner@example.com" || len(w.rows)+len(w.Audits)+len(w.Sent) != 0 {
				t.Errorf("members %d, owner %s: want the machine as it was and nothing sent", len(w.Members), w.ownerEmail())
			}
		}},
		{name: "a new owner while the machine is moving", prep: func(w *staffWorld) { w.handedOver(); w.moving = true },
			body: `{"owner_email":"alice@example.com"}`, want: 409, wantError: "machine_moving"},
		{name: "a limit while the machine is moving", prep: func(w *staffWorld) { w.handedOver(); w.moving = true },
			body: `{"restore_limit":1}`, want: 200, wantMail: "none", wantAudit: []string{"portal_limits_update"}},
		{name: "the same owner while a restore is open", prep: func(w *staffWorld) { w.handedOver(); w.restoreOpen = true },
			body: `{"owner_email":"owner@example.com","restore_limit":1}`, want: 200, wantMail: "none"},
		{name: "an address that is not one", body: `{"owner_email":"not an address"}`, want: 422, wantError: "invalid_request", wantDetail: "owner_email"},
		{name: "a new owner removes the old owner's people", prep: func(w *staffWorld) {
			w.handedOver()
			w.Members[w.AddUser("bob@example.com", false)] = []string{"control.start"}
		}, body: `{"owner_email":"alice@example.com"}`, want: 200, wantMail: "sent",
			wantAudit: []string{"portal_owner_change"}, check: func(t *testing.T, w *staffWorld) {
				if len(w.Members) != 0 || w.ownerEmail() != "alice@example.com" {
					t.Errorf("members %d, owner %s; want none and the new owner", len(w.Members), w.ownerEmail())
				}
			}},
		{name: "a new owner whose invite cannot go out keeps the people and the owner", prep: func(w *staffWorld) {
			w.handedOver()
			w.Members[w.AddUser("bob@example.com", false)] = []string{"control.start"}
			delete(w.Settings, portal.KeyPublicURL)
		}, body: `{"owner_email":"alice@example.com"}`, want: 409, wantError: "invites_not_set_up", check: func(t *testing.T, w *staffWorld) {
			if len(w.Members) != 1 || w.ownerEmail() != "owner@example.com" || len(w.rows)+len(w.Audits) != 0 {
				t.Errorf("members %d, owner %s, audits %d; want the machine as it was", len(w.Members), w.ownerEmail(), len(w.rows)+len(w.Audits))
			}
		}},
		{name: "the same owner in another case only changes the limits", prep: func(w *staffWorld) {
			w.handedOver()
			w.Members[w.AddUser("bob@example.com", false)] = []string{"control.start"}
		}, body: `{"owner_email":"Owner@Example.com","snapshot_limit":9}`, want: 200, wantMail: "none",
			wantAudit: []string{"portal_limits_update"}, check: func(t *testing.T, w *staffWorld) {
				if len(w.Members) != 1 || w.machine.SnapshotLimit != 9 || len(w.Sent) != 0 {
					t.Errorf("members %d, limit %d, mail %d", len(w.Members), w.machine.SnapshotLimit, len(w.Sent))
				}
			}},
		{name: "limits alone", prep: func(w *staffWorld) { w.handedOver() }, body: `{"memory_snapshots":true,"people_limit":0}`, want: 200, wantMail: "none",
			wantAudit: []string{"portal_limits_update"}, check: func(t *testing.T, w *staffWorld) {
				if !w.machine.MemorySnapshots || w.machine.SnapshotLimit != 3 || w.machine.PeopleLimit != 0 {
					t.Errorf("record = %+v", w.machine)
				}
			}},
		{name: "a mail failure still hands the machine over", prep: func(w *staffWorld) { w.SendErr = errors.New("535 auth failed for mailer@mail.example.com") },
			body: `{"owner_email":"alice@example.com"}`, want: 200, wantMail: "failed", check: func(t *testing.T, w *staffWorld) {
				if w.machine == nil || w.ownerEmail() != "alice@example.com" {
					t.Error("the handover was lost with the mail")
				}
			}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newStaffWorld()
			if tc.prep != nil {
				tc.prep(w)
			}
			app := staffApp(t, w, staffGrants("")...)
			status, out := staffDo(t, app, w, http.MethodPut, "", tc.body)
			if status != tc.want {
				t.Fatalf("status = %d %v, want %d", status, out, tc.want)
			}
			if tc.wantError != "" && out["error"] != tc.wantError {
				t.Errorf("error = %v, want %s", out["error"], tc.wantError)
			}
			if d, _ := out["details"].(map[string]any); tc.wantDetail != "" && d[tc.wantDetail] == nil {
				t.Errorf("details = %v, want one for %s", out["details"], tc.wantDetail)
			}
			if tc.wantMail != "" && out["mail"] != tc.wantMail {
				t.Errorf("mail = %v, want %s", out["mail"], tc.wantMail)
			}
			if tc.wantAudit != nil && !slices.Equal(w.actions(), tc.wantAudit) {
				t.Errorf("audit = %v, want %v", w.actions(), tc.wantAudit)
			}
			for _, a := range w.rows {
				if a.cluster != w.Cluster {
					t.Errorf("audit %s: cluster %v, want the path's", a.action, a.cluster)
				}
				for _, secret := range w.Tokens {
					if strings.Contains(a.details, secret.TokenHash) || strings.Contains(a.details, "example.com") {
						t.Errorf("audit %s names a token or an address: %s", a.action, a.details)
					}
				}
			}
			if tc.check != nil {
				tc.check(t, w)
			}
		})
	}
}

// Each staff action on a handed-over machine, and the refusals of its conditions; all audited with the cluster.
func confirmBody(uid string) string {
	return `{"expected_uid":"` + uid + `","expected_created_at":"2026-01-02T03:04:05Z"}`
}

// inReview marks the machine as the identity check left it: stored review time set, no uid and an older age.
func inReview(w *staffWorld) string {
	w.machine.PveUid, w.machine.GuestFirstSeen = "", staffT0.Add(-time.Hour)
	w.machine.ReviewNeededAt = pgtype.Timestamptz{Time: staffT0, Valid: true}
	return ""
}

func TestPortalStaffActions(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, method, suffix string
		body                 string
		prep                 func(w *staffWorld) (suffix string)
		want                 int
		wantError            string
		wantField            string // the field a 422's details name
		wantAudit            string
		wantMail             string // the answer's mail
		check                func(t *testing.T, w *staffWorld)
	}{
		{name: "suspend", method: "POST", suffix: "/suspend", want: 204, wantAudit: "portal_suspend", check: func(t *testing.T, w *staffWorld) {
			if !w.machine.SuspendedAt.Valid {
				t.Error("not suspended")
			}
		}},
		{name: "resume", method: "POST", suffix: "/resume", want: 204, wantAudit: "portal_resume"},
		{name: "detach", method: "DELETE", want: 204, wantAudit: "portal_machine_detached", check: func(t *testing.T, w *staffWorld) {
			if !w.machine.DetachedAt.Valid {
				t.Error("not detached")
			}
		}},
		{name: "confirm a machine in review", method: "POST", suffix: "/confirm-identity", body: confirmBody("uid-1"), prep: inReview,
			want: 204, wantAudit: "portal_identity_confirmed", check: func(t *testing.T, w *staffWorld) {
				if w.machine.ReviewNeededAt.Valid || w.machine.PveUid != "uid-1" || !w.machine.GuestFirstSeen.Equal(staffT0) {
					t.Errorf("record = %+v, want re-anchored to the guest and out of review", w.machine)
				}
				if d := w.rows[0].details; !strings.Contains(d, `"uid":"uid-1"`) || !strings.Contains(d, `"created_at":"2026-01-02T03:04:05Z"`) {
					t.Errorf("audit details %s lack the accepted uid and creation time", d)
				}
			}},
		{name: "confirm a machine the check has not marked yet", method: "POST", suffix: "/confirm-identity", body: confirmBody("uid-1"),
			prep: func(w *staffWorld) string {
				w.machine.PveUid, w.machine.GuestFirstSeen = "", staffT0.Add(-time.Hour) // no uid, another age: decided as review
				return ""
			}, want: 204, wantAudit: "portal_identity_confirmed"},
		{name: "confirm after the guest changed", method: "POST", suffix: "/confirm-identity", body: confirmBody("uid-2"), prep: inReview,
			want: 409, wantError: "identity_changed"},
		{name: "confirm the copy a migration left behind", method: "POST", suffix: "/confirm-identity", body: confirmBody("uid-1"), prep: func(w *staffWorld) string {
			inReview(w)
			vm := w.vms[staffVmid]
			vm.LockState = "migrate"
			w.vms[staffVmid] = vm
			return ""
		}, want: 409, wantError: "guest_migrating"},
		{name: "confirm a template", method: "POST", suffix: "/confirm-identity", body: confirmBody("uid-1"), prep: func(w *staffWorld) string {
			inReview(w)
			vm := w.vms[staffVmid]
			vm.Template = true
			w.vms[staffVmid] = vm
			return ""
		}, want: 409, wantError: "identity_changed"},
		{name: "confirm a guest of another type", method: "POST", suffix: "/confirm-identity", body: confirmBody("uid-1"), prep: func(w *staffWorld) string {
			inReview(w)
			w.machine.GuestType = "lxc" // handed over as a container; a VM holds the VMID now
			return ""
		}, want: 409, wantError: "identity_changed"},
		{name: "confirm a guest whose kind changed after the permission check", method: "POST", suffix: "/confirm-identity", body: confirmBody("uid-1"), prep: func(w *staffWorld) string {
			inReview(w)
			w.machine.GuestType = "lxc"
			w.vmTypeSeq = []string{"qemu", "lxc"} // a VM when the caller was checked, the record's container in the transaction
			return ""
		}, want: 409, wantError: "identity_changed"},
		{name: "confirm a machine not in review", method: "POST", suffix: "/confirm-identity", body: confirmBody("uid-1"), want: 409, wantError: "not_in_review"},
		{name: "add a person while the machine is moving", method: "POST", suffix: "/users", body: `{"email":"bob@example.com","permissions":[],"expected_owner_id":"$OWNER"}`,
			prep: func(w *staffWorld) string { w.moving = true; return "" }, want: 409, wantError: "machine_moving"},
		{name: "confirm while the machine is moving", method: "POST", suffix: "/confirm-identity", body: confirmBody("uid-1"),
			prep: func(w *staffWorld) string { w.moving = true; return inReview(w) }, want: 409, wantError: "machine_moving"},
		{name: "remove a member", method: "DELETE", prep: func(w *staffWorld) string {
			id := w.AddUser("bob@example.com", false)
			w.Members[id] = []string{"control.start"}
			return "/users/" + id.String()
		}, want: 204, wantAudit: "portal_person_removed", check: func(t *testing.T, w *staffWorld) {
			if len(w.Members) != 0 {
				t.Error("member still there")
			}
		}},
		{name: "remove the owner", method: "DELETE", prep: func(w *staffWorld) string { return "/users/" + w.Owner.String() },
			want: 409, wantError: "is_owner"},
		{name: "remove a stranger", method: "DELETE", prep: func(w *staffWorld) string { return "/users/" + uuid.NewString() }, want: 404},
		{name: "add a person", method: "POST", suffix: "/users", body: `{"email":"bob@example.com","permissions":["snapshot.create"],"expected_owner_id":"$OWNER"}`,
			want: 200, wantAudit: "portal_person_added", check: func(t *testing.T, w *staffWorld) {
				bob, ok := w.member("bob@example.com")
				if !ok || !slices.Equal(w.Members[bob], []string{"snapshot.read", "snapshot.create"}) || len(w.Tokens) != 1 ||
					!slices.Equal(w.sentTo(), []string{"bob@example.com"}) {
					t.Errorf("members %v, tokens %d, mail %v; want bob added with the implied read, a link and its mail", w.Members, len(w.Tokens), w.sentTo())
				}
				if d := w.rows[0].details; !strings.Contains(d, `"user_id":"`+bob.String()+`"`) || strings.Contains(d, "bob@") {
					t.Errorf("audit details %s: want the account's id and never the address", d)
				}
			}},
		{name: "add a person with what is turned off for the machine", method: "POST", suffix: "/users", body: `{"email":"bob@example.com","permissions":["snapshot.create"],"expected_owner_id":"$OWNER"}`,
			prep: func(w *staffWorld) string { w.machine.DeniedPermissions = []string{"snapshot.create"}; return "" }, want: 422, wantError: "invalid_request", wantField: "permissions"},
		{name: "add the owner's address", method: "POST", suffix: "/users", body: `{"email":"Owner@Example.com","permissions":[],"expected_owner_id":"$OWNER"}`,
			want: 409, wantError: "already_member", check: func(t *testing.T, w *staffWorld) {
				if len(w.Members) != 0 || len(w.Sent) != 0 {
					t.Error("the owner was added again or mailed")
				}
			}},
		{name: "add past the people limit", method: "POST", suffix: "/users", body: `{"email":"carol@example.com","permissions":[],"expected_owner_id":"$OWNER"}`,
			prep: func(w *staffWorld) string {
				w.PeopleLimit = 1
				w.Members[w.AddUser("bob@example.com", false)] = []string{"control.start"}
				return ""
			}, want: 409, wantError: "too_many_people", check: func(t *testing.T, w *staffWorld) {
				if _, ok := w.member("carol@example.com"); ok || len(w.Members) != 1 || len(w.Sent) != 0 {
					t.Error("a person was added past the limit")
				}
			}},
		{name: "add with an unknown permission", method: "POST", suffix: "/users", body: `{"email":"bob@example.com","permissions":["machine.read"],"expected_owner_id":"$OWNER"}`,
			want: 422, wantError: "invalid_request", wantField: "permissions"},
		// The invite's refusal of an unusable account names the dialog's field, not the handover's owner_email.
		{name: "add a deactivated account", method: "POST", suffix: "/users", body: `{"email":"dave@example.com","permissions":[],"expected_owner_id":"$OWNER"}`,
			prep: func(w *staffWorld) string {
				id := w.AddUser("dave@example.com", false)
				for i := range w.Users {
					if w.Users[i].ID == id {
						w.Users[i].IsActive = false
					}
				}
				return ""
			}, want: 422, wantError: "invalid_request", wantField: "email"},
		{name: "add for an owner the machine no longer has", method: "POST", suffix: "/users",
			body: `{"email":"bob@example.com","permissions":[],"expected_owner_id":"00000000-0000-4000-8000-000000000001"}`,
			want: 409, wantError: "conflict", check: func(t *testing.T, w *staffWorld) {
				if len(w.Members) != 0 || len(w.Sent) != 0 || len(w.Audits) != 0 {
					t.Error("a person meant for another owner was added, mailed or audited")
				}
			}},
		{name: "resend to a person with no password yet", method: "POST", prep: func(w *staffWorld) string {
			id := w.AddUser("bob@example.com", true)
			w.Members[id] = []string{"control.start"}
			return "/users/" + id.String() + "/resend"
		}, want: 200, wantAudit: "portal_invite_resent", check: func(t *testing.T, w *staffWorld) {
			if len(w.Tokens) != 1 || !slices.Equal(w.sentTo(), []string{"bob@example.com"}) || len(w.Members) != 1 {
				t.Errorf("tokens %d, mail %v, members %d; want one fresh link to bob and no change of people", len(w.Tokens), w.sentTo(), len(w.Members))
			}
		}},
		{name: "send the owner a password reset", method: "POST", prep: func(w *staffWorld) string {
			w.Users[0].AuthEpoch = 7 // the owner's: the link is good only at it
			return "/users/" + w.Owner.String() + "/password-reset"
		}, want: 200, wantAudit: "portal_password_reset_sent", wantMail: "sent", check: func(t *testing.T, w *staffWorld) {
			if len(w.ResetTokens) != 1 || len(w.Sent) != 1 || !slices.Equal(w.ResetSuperseded, []uuid.UUID{w.Owner}) {
				t.Fatalf("links %d, mails %d, superseded %v; want one link replacing the owner's earlier ones, mailed", len(w.ResetTokens), len(w.Sent), w.ResetSuperseded)
			}
			link := w.ResetTokens[0]
			_, token, _ := strings.Cut(w.Sent[0].Msg.Text, portaltest.HostURL+"/reset#token=")
			token, _, _ = strings.Cut(token, "\n")
			if w.Sent[0].To != "owner@example.com" || token == "" || auth.HashToken(token) != link.TokenHash ||
				!strings.Contains(w.Sent[0].Msg.HTML, `href="`+portaltest.HostURL+"/reset#token="+token+`"`) ||
				link.UserID != w.Owner || link.CreatedBy.Bytes != w.caller || time.Until(link.ExpiresAt) > 24*time.Hour || link.AuthEpoch != 7 {
				t.Errorf("mail to %s, link %+v: want the owner mailed the stored link's token, made by the caller, for a day, at its epoch", w.Sent[0].To, link)
			}
			if d := w.rows[0].details; !strings.Contains(d, `"user_id":"`+w.Owner.String()+`"`) || strings.Contains(d, token) {
				t.Errorf("audit details %s: want the account's id and never the link", d)
			}
		}},
		{name: "send a person a password reset whose mail fails", method: "POST", prep: func(w *staffWorld) string {
			id := w.AddUser("bob@example.com", false)
			w.Members[id] = []string{"control.start"}
			w.SendErr = errors.New("smtp down")
			return "/users/" + id.String() + "/password-reset"
		}, want: 200, wantAudit: "portal_password_reset_sent", wantMail: "failed"},
		{name: "send a password reset to an account that holds a role", method: "POST", prep: func(w *staffWorld) string {
			id := w.AddUser("bob@example.com", false)
			w.Members[id] = []string{"control.start"}
			w.Staff = map[uuid.UUID]bool{id: true}
			return "/users/" + id.String() + "/password-reset"
		}, want: 409, wantError: "not_customer_account", check: func(t *testing.T, w *staffWorld) {
			if len(w.ResetTokens) != 0 || len(w.Sent) != 0 {
				t.Error("a staff account was sent a reset link")
			}
		}},
		{name: "send a password reset to a person with no password yet", method: "POST", prep: func(w *staffWorld) string {
			id := w.AddUser("bob@example.com", true)
			w.Members[id] = []string{"control.start"}
			return "/users/" + id.String() + "/password-reset"
		}, want: 409, wantError: "no_password_yet"},
		{name: "send a password reset past the hourly cap", method: "POST", prep: func(w *staffWorld) string {
			w.ResetLinksThisHour = portal.MaxResetLinksPerHour
			return "/users/" + w.Owner.String() + "/password-reset"
		}, want: 429, wantError: "too_many_reset_links", check: func(t *testing.T, w *staffWorld) {
			if len(w.ResetTokens) != 0 || len(w.Sent) != 0 {
				t.Error("a link went out past the cap")
			}
		}},
		{name: "send a password reset to a stranger", method: "POST", prep: func(w *staffWorld) string {
			return "/users/" + w.AddUser("eve@example.com", false).String() + "/password-reset"
		}, want: 404},
		{name: "send a password reset with no mail set up", method: "POST", prep: func(w *staffWorld) string {
			w.Channel = nil
			return "/users/" + w.Owner.String() + "/password-reset"
		}, want: 409, wantError: "invites_not_set_up", check: func(t *testing.T, w *staffWorld) {
			if len(w.ResetTokens) != 0 {
				t.Error("a link was made that no mail can carry")
			}
		}},
		{name: "resend to a person who has a password", method: "POST", prep: func(w *staffWorld) string {
			id := w.AddUser("bob@example.com", false)
			w.Members[id] = []string{"control.start"}
			return "/users/" + id.String() + "/resend"
		}, want: 409, wantError: "not_invited", check: func(t *testing.T, w *staffWorld) {
			if len(w.Tokens) != 0 || len(w.Sent) != 0 {
				t.Error("a link went to an account that has a password")
			}
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newStaffWorld()
			w.handedOver()
			suffix := tc.suffix
			if tc.prep != nil {
				suffix += tc.prep(w)
			}
			// View on containers too: the confirm rows act on a container's record.
			app := staffApp(t, w, append(staffGrants(""), viewContainers)...)
			status, out := staffDo(t, app, w, tc.method, suffix, tc.body)
			if status != tc.want || (tc.wantError != "" && out["error"] != tc.wantError) || (tc.wantMail != "" && out["mail"] != tc.wantMail) {
				t.Fatalf("status = %d %v, want %d %s%s", status, out, tc.want, tc.wantError, tc.wantMail)
			}
			if details, _ := out["details"].(map[string]any); tc.wantField != "" && details[tc.wantField] == nil {
				t.Errorf("details = %v, want one for %s", out["details"], tc.wantField)
			}
			wantAudit := []string{}
			if tc.wantAudit != "" {
				wantAudit = append(wantAudit, tc.wantAudit)
			}
			// A resend writes the invite's own row as well.
			got := slices.DeleteFunc(w.actions(), func(a string) bool { return a == "portal_invite" })
			if !slices.Equal(got, wantAudit) && (len(got) != 0 || len(wantAudit) != 0) {
				t.Errorf("audit = %v, want %v", got, wantAudit)
			}
			for _, a := range w.rows {
				if a.cluster != w.Cluster {
					t.Errorf("audit %s has no cluster", a.action)
				}
			}
			if tc.check != nil {
				tc.check(t, w)
			}
		})
	}

	// A guest that is not handed over answers 404 to every action, and GET its defaults.
	for _, a := range []struct{ method, suffix, body string }{
		{"POST", "/suspend", ""}, {"POST", "/resume", ""}, {"DELETE", "", ""},
		{"DELETE", "/users/" + uuid.NewString(), ""}, {"POST", "/users/" + uuid.NewString() + "/resend", ""},
		{"POST", "/users/" + uuid.NewString() + "/password-reset", ""},
		{"POST", "/users", `{"email":"bob@example.com","permissions":[],"expected_owner_id":"$OWNER"}`},
	} {
		w := newStaffWorld()
		app := staffApp(t, w, staffGrants("")...)
		if status, _ := staffDo(t, app, w, a.method, a.suffix, a.body); status != http.StatusNotFound {
			t.Errorf("%s %s on a guest not handed over = %d, want 404", a.method, a.suffix, status)
		}
	}
	w := newStaffWorld()
	app := staffApp(t, w, staffGrants("")...)
	status, out := staffDo(t, app, w, "GET", "", "")
	d, _ := out["defaults"].(map[string]any)
	if status != 200 || out["handed_over"] != false || d["snapshot_limit"] != float64(3) || d["people_limit"] != float64(5) || d["memory_snapshots"] != false || d["backup_limit"] != float64(3) {
		t.Errorf("GET on a guest not handed over = %d %v", status, out)
	}
}

var viewContainers = auth.ScopedPermission{Action: "view", Resource: "container", ScopeType: "global"}

// Every action on a handed-over machine needs view on its kind, as the lists show it: a caller who may
// view only VMs gets 403 on a container's machine and changes nothing; view on containers lets it through.
func TestPortalStaffActionsNeedViewOnTheMachinesKind(t *testing.T) {
	t.Parallel()
	for _, a := range []struct{ name, method, suffix string }{
		{"suspend", "POST", "/suspend"}, {"resume", "POST", "/resume"}, {"detach", "DELETE", ""},
		{"remove a person", "DELETE", "/users/%s"}, {"resend", "POST", "/users/%s/resend"},
		{"send a password reset", "POST", "/users/%s/password-reset"},
	} {
		for _, viewsContainers := range []bool{false, true} {
			w := newStaffWorld()
			w.handedOver()
			vm := w.vms[staffVmid]
			vm.Type, w.machine.GuestType = "lxc", "lxc"
			w.vms[staffVmid] = vm
			person := w.AddUser("bob@example.com", a.name != "send a password reset") // a reset needs a password set
			w.Members[person] = []string{"control.start"}
			grants := staffGrants("")
			if viewsContainers {
				grants = append(grants, viewContainers)
			}
			suffix := a.suffix
			if strings.Contains(suffix, "%s") {
				suffix = fmt.Sprintf(suffix, person)
			}
			status, _ := staffDo(t, staffApp(t, w, grants...), w, a.method, suffix, "")
			if viewsContainers && (status < 200 || status > 299) {
				t.Errorf("%s with view on containers = %d, want it done", a.name, status)
			}
			if !viewsContainers && (status != http.StatusForbidden || len(w.actions()) != 0 || len(w.Sent) != 0 ||
				w.machine.SuspendedAt.Valid || w.machine.DetachedAt.Valid || len(w.Members) != 1) {
				t.Errorf("%s with view on VMs only = %d, audit %v, mail %d, record %+v, people %d; want 403 and nothing changed",
					a.name, status, w.actions(), len(w.Sent), w.machine, len(w.Members))
			}
		}
	}
	// The action is on the record checked: a container's record handed over in its place after the check is refused.
	for _, a := range []struct{ suffix, body string }{{"/suspend", ""}, {"/users", `{"email":"bob@example.com","permissions":[],"expected_owner_id":"$OWNER"}`}} {
		w := newStaffWorld()
		w.handedOver()
		w.beforeTx = func() {
			swapped := *w.machine
			swapped.ID, swapped.GuestType = uuid.New(), "lxc"
			w.machine = &swapped
		}
		if status, _ := staffDo(t, staffApp(t, w, staffGrants("")...), w, "POST", a.suffix, a.body); status != http.StatusConflict ||
			w.machine.SuspendedAt.Valid || len(w.Members) != 0 || w.written() {
			t.Errorf("POST %s on a record swapped in after the check = %d, suspended %v, people %d, audits %v; want 409 and nothing changed",
				a.suffix, status, w.machine.SuspendedAt.Valid, len(w.Members), w.actions())
		}
	}
}

// GET shows the machine, its owner and people with their real status and the guest's state.
func TestPortalStaffGet(t *testing.T) {
	t.Parallel()
	w := newStaffWorld()
	w.handedOver()
	w.Members[w.AddUser("bob@example.com", true)] = []string{"control.start", "snapshot.read"}
	app := staffApp(t, w, staffGrants("")...)
	status, out := staffDo(t, app, w, "GET", "", "")
	machine, _ := out["machine"].(map[string]any)
	owner, _ := out["owner"].(map[string]any)
	people, _ := out["people"].([]any)
	if status != 200 || out["handed_over"] != true || machine["state"] != "available" || machine["name"] != "VM 100" ||
		owner["email"] != "owner@example.com" || owner["status"] != "active" || len(people) != 1 {
		t.Fatalf("GET = %d %v", status, out)
	}
	if p, _ := people[0].(map[string]any); p["status"] != "invited" || len(p["permissions"].([]any)) != 2 {
		t.Errorf("person = %v, want invited with two permissions", people[0])
	}
	// The restore limit, the attention flag and the last restores (five at most, newest first).
	if machine["backup_schedule"] != "off" { // the portal's name for no schedule, not ""
		t.Errorf("a machine with no schedule: %v", machine["backup_schedule"])
	}
	if machine["restore_limit"] != float64(0) || machine["restore_attention_at"] != nil || len(out["restores"].([]any)) != 0 {
		t.Errorf("a machine with no restore: %v, restores %v", machine, out["restores"])
	}
	w.machine.RestoreLimit = 4
	w.machine.DeniedPermissions = []string{"snapshot.read"}
	w.machine.BackupLimit, w.machine.BackupSchedule, w.machine.BackupHour = 5, "daily", 3
	w.machine.BackupNextAt = pgtype.Timestamptz{Time: staffT0, Valid: true}
	w.machine.RestoreAttentionAt = pgtype.Timestamptz{Time: staffT0, Valid: true}
	w.machine.TenureStartedAt = staffT0
	for i := range 7 {
		w.restores = append(w.restores, db.ListRecentPortalRestoresRow{ID: uuid.New(), State: "failed", Outcome: "failed_empty", Volid: fmt.Sprintf("store01:backup/vzdump-qemu-100-%d.vma.zst", i), BackupTime: staffT0, CreatedAt: staffT0,
			ContainerStorage: "store02"})
	}
	_, out = staffDo(t, app, w, "GET", "", "")
	machine, _ = out["machine"].(map[string]any)
	first, _ := out["restores"].([]any)[0].(map[string]any)
	if machine["restore_limit"] != float64(4) || machine["restore_attention_at"] != staffT0.Format(time.RFC3339) || len(out["restores"].([]any)) != 5 ||
		first["outcome"] != "failed_empty" || first["finished_at"] != nil || machine["tenure_started_at"] != staffT0.Format(time.RFC3339) ||
		machine["backup_limit"] != float64(5) || machine["backup_schedule"] != "daily" || machine["backup_hour"] != float64(3) || machine["backup_next_at"] != staffT0.Format(time.RFC3339) {
		t.Errorf("GET = %v, want the limit, the flag and 5 restores", out)
	}
	// What is off is listed for the machine and left out of what its people may do.
	if p, _ := out["people"].([]any)[0].(map[string]any); fmt.Sprint(machine["denied_permissions"], p["permissions"]) != "[snapshot.read] [control.start]" {
		t.Errorf("off %v, the person's permissions %v", machine["denied_permissions"], p["permissions"])
	}
	// The volume id names a storage: only a caller who may view the cluster's storage sees it.
	if first["volid"] != nil || first["storage"] != nil {
		t.Errorf("a caller without view:storage sees %v", first)
	}
	withStorage := append(staffGrants(""), auth.ScopedPermission{Action: "view", Resource: "storage", ScopeType: "global"})
	_, out = staffDo(t, staffApp(t, w, withStorage...), w, "GET", "", "")
	if first, _ = out["restores"].([]any)[0].(map[string]any); first["volid"] != "store01:backup/vzdump-qemu-100-0.vma.zst" || first["storage"] != "store02" {
		t.Errorf("a caller with view:storage sees %v", first)
	}
	// A container's record on a VMID that now holds a VM: its people need view on containers too.
	w.machine.GuestType = "lxc"
	for _, method := range []string{"GET", "PUT"} {
		if status, _ := staffDo(t, app, w, method, "", "{}"); status != http.StatusForbidden {
			t.Errorf("%s of the other kind's record with view on VMs only = %d, want 403", method, status)
		}
	}
	both := append(staffGrants(""), viewContainers)
	if status, _ := staffDo(t, staffApp(t, w, both...), w, "GET", "", ""); status != http.StatusOK {
		t.Errorf("GET of the other kind's record with view on both = %d, want 200", status)
	}
}

// The list answers only for the clusters where the caller holds manage:portal.
func TestPortalStaffMachinesList(t *testing.T) {
	t.Parallel()
	w := newStaffWorld()
	other, guest := uuid.New(), uuid.New()
	w.machineRows = []db.ListPortalAdminMachinesRow{
		{ID: uuid.New(), ClusterID: w.Cluster, ClusterName: "cluster01", Vmid: 100, GuestType: "qemu", PveUid: "uid-1", GuestFirstSeen: staffT0,
			GuestName: "linux01", GuestUid: pgtype.Text{String: "uid-1", Valid: true}, GuestCreatedAt: pgtype.Timestamptz{Time: staffT0, Valid: true},
			GuestRowType: pgtype.Text{String: "qemu", Valid: true}, OwnerEmail: "alice@example.com", OwnerPending: true, PeopleCount: 2},
		// Restored by staff after a failed restore removed it: not the customer's before they resolve that.
		{ID: uuid.New(), ClusterID: other, ClusterName: "cluster02", Vmid: 101, GuestType: "lxc", PveUid: "uid-2", GuestFirstSeen: staffT0,
			GuestName: "linux02", GuestUid: pgtype.Text{String: "uid-2", Valid: true}, GuestCreatedAt: pgtype.Timestamptz{Time: staffT0, Valid: true},
			GuestRowType: pgtype.Text{String: "lxc", Valid: true}, RestoreState: "failed", RestoreOutcome: "failed_gone", OwnerEmail: "bob@example.com"},
		// A VM's record whose VMID now holds a container.
		{ID: uuid.New(), ClusterID: w.Cluster, ClusterName: "cluster01", Vmid: 102, GuestType: "qemu", PveUid: "uid-3", GuestFirstSeen: staffT0,
			DisplayName: "linux10", GuestName: "linux09", GuestRowType: pgtype.Text{String: "lxc", Valid: true}, OwnerEmail: "alice@example.com"},
	}
	w.machineRows[0].GuestID = pgtype.UUID{Bytes: guest, Valid: true}
	w.machineRows[2].GuestID = pgtype.UUID{Bytes: uuid.New(), Valid: true}
	w.machineRows[1].RestoreAttentionAt = pgtype.Timestamptz{Time: staffT0, Valid: true}
	managePortal := auth.ScopedPermission{Action: "manage", Resource: "portal", ScopeType: "global"}
	viewBoth := []auth.ScopedPermission{{Action: "view", Resource: "vm", ScopeType: "global"}, {Action: "view", Resource: "container", ScopeType: "global"}}
	for _, tc := range []struct {
		name  string
		perms []auth.ScopedPermission
		want  []string // vmids' states
		ids   []uuid.UUID
	}{
		{"global", append(viewBoth, managePortal), []string{"available", "unavailable", "unavailable"}, nil},
		{"one cluster", []auth.ScopedPermission{{Action: "manage", Resource: "portal", ScopeType: "cluster", ScopeID: w.Cluster.String()}, viewBoth[0], viewBoth[1]}, []string{"available", "unavailable"}, []uuid.UUID{w.Cluster}},
		// A row shows only to a caller who may view its kind of guest in its cluster.
		{"view of the vm kind only", []auth.ScopedPermission{managePortal, viewBoth[0]}, []string{"available", "unavailable"}, nil},
		{"no view", []auth.ScopedPermission{managePortal}, nil, nil},
		{"none", nil, nil, nil},
	} {
		w.scopeSeen = nil
		app := staffApp(t, w, tc.perms...)
		req := httptest.NewRequest(http.MethodGet, "/portal-admin/machines", nil)
		resp, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		var body struct {
			Items []map[string]any `json:"items"`
			Total int              `json:"total"`
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if err := json.Unmarshal(raw, &body); err != nil || len(body.Items) != len(tc.want) || body.Total != len(tc.want) {
			t.Fatalf("%s: %d %s", tc.name, resp.StatusCode, raw)
		}
		for i, st := range tc.want {
			if body.Items[i]["state"] != st {
				t.Errorf("%s: item %d state = %v, want %s", tc.name, i, body.Items[i]["state"], st)
			}
		}
		if !slices.Equal(w.scopeSeen, tc.ids) {
			t.Errorf("%s: the query was scoped to %v, want %v", tc.name, w.scopeSeen, tc.ids)
		}
		if tc.name == "global" && (body.Items[0]["restore_attention_at"] != nil || body.Items[1]["restore_attention_at"] != staffT0.Format(time.RFC3339)) {
			t.Errorf("attention = %v and %v, want none and the flag of the second", body.Items[0]["restore_attention_at"], body.Items[1]["restore_attention_at"])
		}
		if tc.name == "global" && (body.Items[0]["owner_status"] != "invited" || body.Items[0]["guest_name"] != "linux01" || body.Items[1]["kind"] != "container" || body.Items[1]["guest_name"] != "linux02") {
			t.Errorf("rows = %v", body.Items)
		}
		// The container is not that machine, and this caller may view only VMs: the stored name, no link.
		if tc.name == "view of the vm kind only" && (body.Items[0]["guest_id"] != guest.String() || body.Items[1]["guest_id"] != nil || body.Items[1]["guest_name"] != "linux10") {
			t.Errorf("rows = %v, want a link for VMID 100 alone and the record's stored name for 102", body.Items)
		}
	}
}

// destroyHookDBTX answers the destroy hook's one statement and records the audit row.
type destroyHookDBTX struct {
	id      uuid.UUID
	noRow   bool
	failure error
	audits  [][]any
}

func (d *destroyHookDBTX) Exec(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	if strings.Contains(sql, "-- name: InsertAuditLog ") {
		d.audits = append(d.audits, args)
		return pgconn.NewCommandTag("INSERT 1"), nil
	}
	return pgconn.CommandTag{}, errCaptured
}

func (*destroyHookDBTX) Query(context.Context, string, ...any) (pgx.Rows, error) {
	return nil, errCaptured
}

func (d *destroyHookDBTX) QueryRow(_ context.Context, sql string, _ ...any) pgx.Row {
	switch {
	case !strings.Contains(sql, "-- name: DetachPortalMachineByGuest :one"):
		return failRow{err: errCaptured}
	case d.failure != nil:
		return failRow{err: d.failure}
	case d.noRow:
		return failRow{err: pgx.ErrNoRows}
	}
	return replayRow{row: struct{ ID uuid.UUID }{d.id}}
}

// A destroyed guest's active record is detached and audited with the reason and the cluster; a guest
// that was never handed over, or a failing detach, writes nothing and does not fail the destroy.
func TestDetachPortalOnDestroy(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		dbtx *destroyHookDBTX
		want int
	}{
		{"handed over", &destroyHookDBTX{id: uuid.New()}, 1},
		{"not handed over", &destroyHookDBTX{noRow: true}, 0},
		{"the detach fails", &destroyHookDBTX{failure: errors.New("db down")}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cluster := uuid.New()
			app := fiber.New()
			app.Get("/", func(c fiber.Ctx) error {
				c.Locals("user_id", uuid.New())
				detachPortalOnDestroy(c, db.New(tc.dbtx), nil, cluster, 100)
				return c.SendStatus(204)
			})
			resp, err := app.Test(httptest.NewRequest("GET", "/", nil))
			if err != nil || resp.StatusCode != 204 {
				t.Fatalf("destroy answered %v, %v", resp, err)
			}
			if len(tc.dbtx.audits) != tc.want {
				t.Fatalf("%d audit rows, want %d", len(tc.dbtx.audits), tc.want)
			}
			if tc.want == 1 {
				row := fmt.Sprint(tc.dbtx.audits[0]...)
				for _, part := range []string{"portal_machine_detached", tc.dbtx.id.String(), `"reason":"destroyed"`} {
					if !strings.Contains(row, part) && !strings.Contains(string(tc.dbtx.audits[0][len(tc.dbtx.audits[0])-2].([]byte)), part) {
						t.Errorf("the audit row lacks %s: %v", part, tc.dbtx.audits[0])
					}
				}
			}
		})
	}
}

// Both destroy handlers call the hook: a destroyed guest's portal record must not outlive it.
func TestDestroyHandlersDetachThePortalRecord(t *testing.T) {
	t.Parallel()
	_, files := parseGoFiles(t, ".")
	found := map[string]bool{}
	for _, file := range files {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || (fn.Name.Name != "DestroyVM" && fn.Name.Name != "DestroyContainer") {
				continue
			}
			ast.Inspect(fn, func(n ast.Node) bool {
				if call, ok := n.(*ast.CallExpr); ok {
					if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "detachPortalOnDestroy" {
						found[fn.Name.Name] = true
					}
				}
				return true
			})
		}
	}
	if !found["DestroyVM"] || !found["DestroyContainer"] {
		t.Errorf("detachPortalOnDestroy is called by %v, want DestroyVM and DestroyContainer", found)
	}
}

// Nobody hands over, re-owns or re-confirms through the portal what they could not do themselves: a caller
// with manage:portal but short of one of view, execute, console, manage and delete on the guest's kind is
// refused, and nothing is written; GET needs view alone.
func TestPortalStaffNeedsWhatItGrants(t *testing.T) {
	t.Parallel()
	routes := []struct {
		name, method, suffix, body string
		prep                       func(w *staffWorld)
		needs                      []string
	}{
		{"a new handover", "PUT", "", `{"owner_email":"alice@example.com"}`, func(*staffWorld) {}, handoverNeeds},
		{"a new owner", "PUT", "", `{"owner_email":"alice@example.com"}`, func(w *staffWorld) { w.handedOver() }, handoverNeeds},
		{"a confirmation", "POST", "/confirm-identity", confirmBody("uid-1"), func(w *staffWorld) { w.handedOver(); inReview(w) }, handoverNeeds},
		{"a person added", "POST", "/users", `{"email":"bob@example.com","permissions":[],"expected_owner_id":"$OWNER"}`, func(w *staffWorld) { w.handedOver() }, handoverNeeds},
		{"a read", "GET", "", "", func(w *staffWorld) { w.handedOver() }, []string{"view"}},
	}
	for _, rt := range routes {
		for _, missing := range handoverNeeds {
			t.Run(rt.name+" without "+missing, func(t *testing.T) {
				t.Parallel()
				w := newStaffWorld()
				rt.prep(w)
				before := w.machine
				app := staffApp(t, w, staffGrants(missing+":vm")...)
				status, out := staffDo(t, app, w, rt.method, rt.suffix, rt.body)
				want := http.StatusOK
				if slices.Contains(rt.needs, missing) {
					want = http.StatusForbidden
				}
				if rt.name == "a confirmation" && want == http.StatusOK {
					want = http.StatusNoContent
				}
				if status != want {
					t.Fatalf("status = %d %v, want %d", status, out, want)
				}
				if want == http.StatusForbidden && (w.written() || len(w.Sent) != 0 || w.machine != before || (rt.method == "PUT" && before != nil && w.ownerEmail() != "owner@example.com")) {
					t.Errorf("a refused request wrote: audits %v, mail %d", w.actions(), len(w.Sent))
				}
			})
		}
	}
}

// GET shows the identity check's two sides, and null for the guest side when none holds the VMID.
func TestPortalStaffGetIdentity(t *testing.T) {
	t.Parallel()
	for _, gone := range []bool{false, true} {
		w := newStaffWorld()
		w.handedOver()
		if gone {
			delete(w.vms, staffVmid)
		}
		status, out := staffDo(t, staffApp(t, w, staffGrants("")...), w, "GET", "", "")
		id, _ := out["identity"].(map[string]any)
		stored, _ := id["stored"].(map[string]any)
		current, has := id["current"].(map[string]any)
		if status != 200 || stored["uid"] != "uid-1" || stored["type"] != "qemu" || stored["first_seen"] != "2026-01-02T03:04:05Z" {
			t.Fatalf("identity = %v", out["identity"])
		}
		if gone == has || (!gone && (current["uid"] != "uid-1" || current["created_at"] != "2026-01-02T03:04:05Z" || current["name"] != "VM 100")) {
			t.Errorf("gone=%v: current = %v", gone, id["current"])
		}
	}
}

// A database error inside Resend's transaction is a 500, not a conflict the person could act on.
func TestPortalStaffResendDatabaseError(t *testing.T) {
	t.Parallel()
	w := newStaffWorld()
	w.handedOver()
	id := w.AddUser("bob@example.com", true)
	w.Members[id] = []string{"control.start"}
	h := w.handler()
	h.q = &failingUserReads{staffWorld: w}
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error { c.Locals("user_id", w.caller); return c.Next() })
	props := apischema.Properties{
		"cluster_id": {Type: apischema.String, Format: "uuid", Source: apischema.SourcePath},
		"vmid":       {Type: apischema.Integer, Source: apischema.SourcePath},
		"user_id":    {Type: apischema.String, Format: "uuid", Source: apischema.SourcePath},
	}
	app.Post("/clusters/:cluster_id/guests/:vmid/portal/users/:user_id/resend", withRequestParams(t, props, []string{"cluster_id", "vmid", "user_id"}, h.Resend))
	h.begin = func(_ context.Context, fn func(portalStaffTx) error) error {
		return fn(&failingUserReads{staffWorld: w, inTx: true})
	}
	status, out := staffDo(t, app, w, "POST", "/users/"+id.String()+"/resend", "")
	if status != http.StatusInternalServerError || w.written() || len(w.Sent) != 0 {
		t.Errorf("status = %d %v, audits %v, mail %d; want 500 and nothing written", status, out, w.actions(), len(w.Sent))
	}
}

// failingUserReads answers the person's read inside the transaction with a database error.
type failingUserReads struct {
	*staffWorld
	inTx bool
}

func (f *failingUserReads) GetUserByID(ctx context.Context, id uuid.UUID) (db.User, error) {
	if f.inTx {
		return db.User{}, errors.New("connection reset")
	}
	return f.staffWorld.GetUserByID(ctx, id)
}

// containerGrants is staffGrants for containers.
func containerGrants() []auth.ScopedPermission {
	out := make([]auth.ScopedPermission, 0, 1+len(handoverNeeds))
	out = append(out, auth.ScopedPermission{Action: "manage", Resource: "portal", ScopeType: "global"})
	for _, a := range handoverNeeds {
		out = append(out, auth.ScopedPermission{Action: a, Resource: "container", ScopeType: "global"})
	}
	return out
}

// A container that gives its customer a path to the node is handed over, re-owned or confirmed only
// with the acknowledgement; each risk is a fixed code, an unreadable configuration refuses (503), a VM
// and a clean container are not asked.
func TestPortalStaffContainerRisks(t *testing.T) {
	t.Parallel()
	unpriv := proxmox.VMConfig{"unprivileged": float64(1)}
	flex := func(v string) *proxmox.FlexString { f := proxmox.FlexString(v); return &f }
	with := func(k string, v any) proxmox.VMConfig {
		cfg := proxmox.VMConfig{"unprivileged": float64(1)}
		cfg[k] = v
		return cfg
	}
	tests := []struct {
		name    string
		cfg     proxmox.VMConfig
		pending []proxmox.GuestPendingEntry
		vm      bool
		err     error
		want    []string
	}{
		{name: "privileged (no unprivileged key)", cfg: proxmox.VMConfig{}, want: []string{"privileged"}},
		{name: "a host bind mount", cfg: with("mp0", "/srv/data,mp=/data"), want: []string{"host_mount"}},
		{name: "a storage volume mount is not a bind mount", cfg: with("mp0", "store01:vm-100-disk-1,mp=/data,size=8G")},
		{name: "a device", cfg: with("dev0", "/dev/dri/card0"), want: []string{"device"}},
		{name: "raw lxc settings", cfg: with("lxc", []any{[]any{"lxc.cgroup2.devices.allow", "a"}}), want: []string{"raw_lxc"}},
		{name: "a hand-written environment line is raw lxc", cfg: with("lxc", []any{[]any{"lxc.environment", "A=1"}}), want: []string{"raw_lxc"}},
		{name: "the lines PVE writes for an OCI container are not", cfg: with("lxc", []any{[]any{"lxc.init.cwd", "/app"}, []any{"lxc.signal.halt", "SIGTERM"}})},
		{name: "a PVE line beside a hand-written one", cfg: with("lxc", []any{[]any{"lxc.init.uid", "1000"}, []any{"lxc.hook.pre-start", "x"}}), want: []string{"raw_lxc"}},
		{name: "an lxc entry that is not a list", cfg: with("lxc", "lxc.mount.entry: x"), want: []string{"raw_lxc"}},
		{name: "volume= spelling", cfg: with("mp0", "mp=/d,volume=/srv"), want: []string{"host_mount"}},
		{name: "a positional volume after other options", cfg: with("mp0", "mp=/d,,/srv"), want: []string{"host_mount"}},
		{name: "a rootfs on a host path", cfg: with("rootfs", "/srv/root,size=8G"), want: []string{"host_mount"}},
		{name: "a bind mount queued for deletion still shows", cfg: unpriv,
			pending: []proxmox.GuestPendingEntry{{Key: "mp0", Value: flex("/srv,mp=/d"), Delete: 1}}, want: []string{"host_mount"}},
		{name: "a device queued for deletion still shows", cfg: unpriv,
			pending: []proxmox.GuestPendingEntry{{Key: "dev0", Value: flex("/dev/x"), Delete: 1}}, want: []string{"device"}},
		{name: "a bind mount queued to be added shows", cfg: unpriv,
			pending: []proxmox.GuestPendingEntry{{Key: "mp1", Pending: flex("/srv,mp=/d")}}, want: []string{"host_mount"}},
		{name: "all of them", cfg: proxmox.VMConfig{"mp1": "/srv,mp=/s", "dev1": "/dev/x", "lxc": []any{[]any{"lxc.mount.entry", "x"}}},
			want: []string{"privileged", "host_mount", "device", "raw_lxc"}},
		{name: "clean", cfg: unpriv},
		{name: "a VM is not read", cfg: proxmox.VMConfig{}, vm: true},
		{name: "an unreadable configuration", err: errors.New("pve down"), want: []string{"unreadable"}},
	}
	for _, tc := range tests {
		for _, ack := range []bool{false, true} {
			t.Run(tc.name+fmt.Sprintf(" ack=%v", ack), func(t *testing.T) {
				t.Parallel()
				w := newStaffWorld()
				if !tc.vm {
					vm := w.vms[staffVmid]
					vm.Type = "lxc"
					w.vms[staffVmid] = vm
				}
				w.ctConfig, w.ctConfigErr = containerState{Config: tc.cfg, Pending: tc.pending}, tc.err
				app := staffApp(t, w, append(staffGrants(""), containerGrants()...)...)
				body := `{"owner_email":"alice@example.com"`
				if ack {
					body += `,"acknowledge_risks":true`
				}
				status, out := staffDo(t, app, w, http.MethodPut, "", body+"}")
				switch {
				case tc.want == nil || tc.vm:
					if status != 200 || (tc.vm && w.ctReads != 0) {
						t.Fatalf("status %d %v, reads %d; want a handover without a read of a VM", status, out, w.ctReads)
					}
				case tc.err != nil: // fail closed, flag or not
					if status != 503 || w.machine != nil || w.written() {
						t.Fatalf("status %d %v; want 503 and nothing written", status, out)
					}
				case !ack:
					if status != 422 || out["error"] != "container_risks" || fmt.Sprint(out["risks"]) != fmt.Sprint(tc.want) || w.machine != nil || w.written() {
						t.Fatalf("status %d %v; want 422 container_risks %v and nothing written", status, out, tc.want)
					}
				default:
					if status != 200 || !strings.Contains(w.rows[0].details, `"acknowledged_risks":["`+strings.Join(tc.want, `","`)+`"]`) {
						t.Fatalf("status %d %v, audit %v; want the handover with the risks audited", status, out, w.rows)
					}
				}
			})
		}
	}
}

// Owner change and confirm-identity ask the same; a limits-only PUT does not re-read; GET lists the risks and
// does not fail on an unreadable configuration.
func TestPortalStaffContainerRisksOtherPaths(t *testing.T) {
	t.Parallel()
	setup := func() (*staffWorld, *fiber.App) {
		w := newStaffWorld()
		vm := w.vms[staffVmid]
		vm.Type = "lxc"
		w.vms[staffVmid] = vm
		w.handedOver()
		w.machine.GuestType = "lxc"
		w.ctConfig = containerState{Config: proxmox.VMConfig{}} // privileged
		return w, staffApp(t, w, append(staffGrants(""), containerGrants()...)...)
	}
	t.Run("a new owner is asked", func(t *testing.T) {
		t.Parallel()
		w, app := setup()
		if status, out := staffDo(t, app, w, http.MethodPut, "", `{"owner_email":"alice@example.com"}`); status != 422 || out["error"] != "container_risks" || w.ownerEmail() != "owner@example.com" {
			t.Fatalf("status %d %v, owner %s", status, out, w.ownerEmail())
		}
		if status, out := staffDo(t, app, w, http.MethodPut, "", `{"owner_email":"alice@example.com","acknowledge_risks":true}`); status != 200 || w.ownerEmail() != "alice@example.com" || !strings.Contains(w.rows[0].details, "acknowledged_risks") {
			t.Fatalf("status %d %v, audit %v", status, out, w.rows)
		}
	})
	t.Run("the same owner and limits only are not asked", func(t *testing.T) {
		t.Parallel()
		w, app := setup()
		for _, body := range []string{`{"snapshot_limit":4}`, `{"owner_email":"Owner@example.com","snapshot_limit":4}`} {
			if status, out := staffDo(t, app, w, http.MethodPut, "", body); status != 200 {
				t.Fatalf("%s: status %d %v", body, status, out)
			}
		}
		if w.ctReads != 0 {
			t.Errorf("config read %d times, want 0", w.ctReads)
		}
	})
	t.Run("confirm-identity is asked", func(t *testing.T) {
		t.Parallel()
		w, app := setup()
		inReview(w)
		if status, out := staffDo(t, app, w, http.MethodPost, "/confirm-identity", confirmBody("uid-1")); status != 422 || out["error"] != "container_risks" {
			t.Fatalf("status %d %v", status, out)
		}
		body := `{"expected_uid":"uid-1","expected_created_at":"2026-01-02T03:04:05Z","acknowledge_risks":true}`
		// One that a failed restore removed goes back to the customer by Resolve alone, the right one too.
		w.machine.PveUid, w.machine.RestoreAttentionAt = "uid-1", pgtype.Timestamptz{Time: staffT0, Valid: true}
		w.restores = []db.ListRecentPortalRestoresRow{{State: "failed", Outcome: "failed_gone"}}
		if status, out := staffDo(t, app, w, http.MethodPost, "/confirm-identity", body); status != 409 || out["error"] != "not_in_review" {
			t.Fatalf("a lost container: status %d %v", status, out)
		}
		w.machine.RestoreAttentionAt = pgtype.Timestamptz{}
		if status, out := staffDo(t, app, w, http.MethodPost, "/confirm-identity", body); status != 204 || !strings.Contains(w.rows[0].details, `"acknowledged_risks":["privileged"]`) {
			t.Fatalf("status %d %v, audit %v", status, out, w.rows)
		}
	})
	t.Run("adding a person asks only when they get the console, on the container's grants", func(t *testing.T) {
		t.Parallel()
		w, app := setup()
		if status, out := staffDo(t, staffApp(t, w, staffGrants("")...), w, http.MethodPost, "/users", `{"email":"bob@example.com","permissions":[],"expected_owner_id":"$OWNER"}`); status != http.StatusForbidden {
			t.Fatalf("with the VM grants alone: status %d %v, want 403", status, out)
		}
		// The answer is the mail alone: the staff view would show the guest now on the VMID unchecked.
		if status, out := staffDo(t, app, w, http.MethodPost, "/users", `{"email":"bob@example.com","permissions":["control.start"],"expected_owner_id":"$OWNER"}`); status != 200 || w.ctReads != 0 || fmt.Sprint(out) != "map[mail:sent]" {
			t.Fatalf("without the console: status %d %v, reads %d; want it added unread, answered with the mail alone", status, out, w.ctReads)
		}
		console := `{"email":"carol@example.com","permissions":["control.console"],"expected_owner_id":"$OWNER"`
		if status, out := staffDo(t, app, w, http.MethodPost, "/users", console+"}"); status != 422 || out["error"] != "container_risks" || len(w.Members) != 1 {
			t.Fatalf("status %d %v, people %d; want 422 container_risks and carol not added", status, out, len(w.Members))
		}
		if status, out := staffDo(t, app, w, http.MethodPost, "/users", console+`,"acknowledge_risks":true}`); status != 200 || len(w.Members) != 2 ||
			!strings.Contains(w.rows[len(w.rows)-1].details, `"acknowledged_risks":["privileged"]`) {
			t.Fatalf("status %d %v, audit %v; want carol added with the risks audited", status, out, w.rows)
		}
	})
	t.Run("GET lists the risks, and survives an unreadable configuration", func(t *testing.T) {
		t.Parallel()
		w, app := setup()
		if status, out := staffDo(t, app, w, http.MethodGet, "", ""); status != 200 || fmt.Sprint(out["risks"]) != "[privileged]" {
			t.Fatalf("status %d risks %v", status, out["risks"])
		}
		w.ctConfig, w.ctConfigErr = containerState{}, errors.New("pve down")
		if status, out := staffDo(t, app, w, http.MethodGet, "", ""); status != 200 || out["risks"] != nil {
			t.Fatalf("status %d risks %v; want 200 without risks", status, out["risks"])
		}
	})
}

// A PUT of limits alone needs the whole handover set, view included, as GET needs view.
func TestPortalStaffLimitsNeedTheHandoverSet(t *testing.T) {
	t.Parallel()
	for _, missing := range handoverNeeds {
		t.Run("without "+missing, func(t *testing.T) {
			t.Parallel()
			w := newStaffWorld()
			w.handedOver()
			app := staffApp(t, w, staffGrants(missing+":vm")...)
			if status, out := staffDo(t, app, w, http.MethodPut, "", `{"snapshot_limit":9}`); status != http.StatusForbidden || w.machine.SnapshotLimit != 3 {
				t.Fatalf("status %d %v, limit %d; want 403 and no change", status, out, w.machine.SnapshotLimit)
			}
		})
	}
}

// Refusals that are not about the container: a caller without the grants learns nothing of the
// container's risks or of its fields, and a guest row that cannot be read is never a pass.
func TestPortalStaffRiskOrderAndGuestRow(t *testing.T) {
	t.Parallel()
	t.Run("403 comes before 422", func(t *testing.T) {
		t.Parallel()
		w := newStaffWorld()
		vm := w.vms[staffVmid]
		vm.Type = "lxc"
		w.vms[staffVmid] = vm
		app := staffApp(t, w, append(staffGrants(""), containerGrants()[:1]...)...) // no container grants
		for _, body := range []string{`{"owner_email":"alice@example.com"}`, `{"snapshot_limit":101}`} {
			if status, out := staffDo(t, app, w, http.MethodPut, "", body); status != http.StatusForbidden || w.ctReads != 0 {
				t.Fatalf("%s: status %d %v, reads %d; want 403 before anything else", body, status, out, w.ctReads)
			}
		}
	})
	t.Run("an owner change the risk read did not cover is a conflict", func(t *testing.T) {
		t.Parallel()
		w := newStaffWorld()
		vm := w.vms[staffVmid]
		vm.Type = "lxc"
		w.vms[staffVmid] = vm
		w.handedOver()
		w.machine.GuestType = "lxc"
		w.ctConfig = containerState{Config: proxmox.VMConfig{}} // privileged
		// The owner differs only once the transaction runs: the read saw the same address.
		w.beforeTx = func() { w.Owner = w.AddUser("other@example.com", false) }
		app := staffApp(t, w, append(staffGrants(""), containerGrants()...)...)
		body := `{"owner_email":"owner@example.com","acknowledge_risks":true}`
		if status, out := staffDo(t, app, w, http.MethodPut, "", body); status != http.StatusConflict || out["error"] != "conflict" || w.written() {
			t.Fatalf("status %d %v, audits %v; want 409 conflict and nothing written", status, out, w.actions())
		}
	})
	// Gone, not clean, and not a 503 that no retry clears, on each route that reads a container's risks.
	t.Run("a container whose row is gone is identity_changed", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct{ method, suffix, body string }{
			{http.MethodPut, "", `{"owner_email":"alice@example.com"}`},
			{http.MethodPost, "/users", `{"email":"bob@example.com","permissions":["control.console"],"expected_owner_id":"$OWNER"}`},
			{http.MethodPost, "/confirm-identity", confirmBody("uid-1")},
		} {
			w := newStaffWorld()
			w.handedOver()
			w.machine.GuestType = "lxc"
			delete(w.vms, staffVmid)
			app := staffApp(t, w, append(staffGrants(""), containerGrants()...)...)
			if status, out := staffDo(t, app, w, tc.method, tc.suffix, tc.body); status != http.StatusConflict || out["error"] != "identity_changed" || w.written() {
				t.Errorf("%s %q: status %d %v, written %v; want 409 identity_changed and nothing written", tc.method, tc.suffix, status, out, w.written())
			}
		}
	})
}

// readdressedStaff changes the account's address while the invite waits on the address lock.
type readdressedStaff struct {
	*staffWorld
	id uuid.UUID
}

func (w readdressedStaff) LockPortalInviter(_ context.Context, key string) error {
	readdress(w.InviteWorld, w.id, key)
	return nil
}

func readdress(w *portaltest.InviteWorld, id uuid.UUID, key string) {
	for i := range w.Users {
		if w.Users[i].ID == id && strings.HasPrefix(key, "address:") {
			w.Users[i].Email = "moved@example.com"
		}
	}
}

// A resend whose account changes its address meanwhile makes no account for the old one
// and mails nobody.
func TestPortalStaffResendOfAChangedAddress(t *testing.T) {
	t.Parallel()
	for _, person := range []bool{false, true} {
		w := newStaffWorld()
		id := w.handedOver()
		if person {
			id = w.AddUser("amy@example.com", true)
			w.Members[id] = []string{pStart}
		}
		h := w.handler()
		h.begin = func(_ context.Context, fn func(portalStaffTx) error) error {
			return fn(readdressedStaff{w, id})
		}
		app := fiber.New(fiber.Config{ErrorHandler: portalErrorHandler})
		app.Use(func(c fiber.Ctx) error {
			c.Locals("user_id", w.caller)
			c.Locals("rbac_engine", &permsEngine{perms: staffGrants("")})
			return c.Next()
		})
		props := apischema.Properties{
			"cluster_id": {Type: apischema.String, Format: "uuid", Source: apischema.SourcePath},
			"vmid":       {Type: apischema.Integer, Source: apischema.SourcePath},
			"user_id":    {Type: apischema.String, Format: "uuid", Source: apischema.SourcePath},
		}
		app.Post("/:cluster_id/:vmid/:user_id", withRequestParams(t, props, []string{"cluster_id", "vmid", "user_id"}, h.Resend))
		users := len(w.Users)
		resp, err := app.Test(httptest.NewRequest(http.MethodPost, fmt.Sprintf("/%s/%d/%s", w.Cluster, staffVmid, id), nil))
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusConflict || len(w.Users) != users || len(w.Sent) != 0 {
			t.Errorf("person=%t: status %d, %d accounts (want %d), %d mails", person, resp.StatusCode, len(w.Users), users, len(w.Sent))
		}
	}
}
