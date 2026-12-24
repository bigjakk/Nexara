package portal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	db "github.com/bigjakk/nexara/internal/db/generated"
)

func ps(s ...string) []Permission {
	out := make([]Permission, len(s))
	for i, v := range s {
		out[i] = Permission(v)
	}
	return out
}

func TestNormalize(t *testing.T) {
	t.Parallel()
	if got := len(Checkbox()); got != 18 {
		t.Fatalf("Checkbox has %d entries, want 18", got)
	}
	tests := []struct {
		name    string
		in      []Permission
		want    []Permission
		wantErr bool
	}{
		{"empty", nil, []Permission{}, false},
		{"dedupe and order", ps("control.stop", "control.start", "control.stop"), ps("control.start", "control.stop"), false},
		{"snapshot implies read", ps("snapshot.delete"), ps("snapshot.read", "snapshot.delete"), false},
		{"restore implies backup read", ps("backup.restore"), ps("backup.read", "backup.restore"), false},
		{"create and delete imply backup read", ps("backup.delete", "backup.create"), ps("backup.read", "backup.create", "backup.delete"), false},
		{"user implies read", ps("user.update", "activity.read"), ps("user.read", "user.update", "activity.read"), false},
		{"unknown", ps("control.fly"), nil, true},
		{"machine.read is not a checkbox", ps("machine.read"), nil, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := Normalize(tc.in)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			if fmt.Sprint(got) != fmt.Sprint(tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestKnown(t *testing.T) {
	t.Parallel()
	for p, want := range map[Permission]bool{
		MachineRead: true, ControlStart: true, ActivityRead: true, "machine.write": false, "": false, "control": false,
	} {
		if got := Known(p); got != want {
			t.Errorf("Known(%q) = %v, want %v", p, got, want)
		}
	}
}

func TestGrantRules(t *testing.T) {
	t.Parallel()
	held := ps("control.start", "snapshot.read")
	tests := []struct {
		name  string
		owner bool
		set   []Permission
		want  bool
	}{
		{"owner anything", true, ps("user.delete"), true},
		{"member within own set", false, ps("control.start"), true},
		{"member empty set", false, nil, true},
		{"member beyond own set", false, ps("control.start", "control.stop"), false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			granter := held
			if tc.owner {
				granter = Held(true, nil, nil)
			}
			if got := MayGrant(granter, tc.set); got != tc.want {
				t.Errorf("MayGrant = %v, want %v", got, tc.want)
			}
			if got := MayManage(tc.owner, held, tc.set, false); got != tc.want {
				t.Errorf("MayManage = %v, want %v", got, tc.want)
			}
		})
	}
}

// What the provider turned off is held by nobody on the machine, the owner included, and a read
// that is off takes what needs it along.
func TestDeniedPermissions(t *testing.T) {
	t.Parallel()
	off, err := NormalizeDenied(ps("backup.read", "control.console", "control.console"))
	if want := "[control.console backup.read backup.create backup.restore backup.delete]"; err != nil || fmt.Sprint(off) != want {
		t.Fatalf("NormalizeDenied = %v, %v; want %s", off, err, want)
	}
	for _, bad := range []Permission{MachineRead, "control.fly", ""} {
		if _, err := NormalizeDenied([]Permission{bad}); err == nil {
			t.Errorf("NormalizeDenied took %q", bad)
		}
	}
	tests := []struct {
		name           string
		owner          bool
		stored, denied []string
		want           string
	}{
		{"an owner, nothing off", true, nil, nil, fmt.Sprint(Checkbox())},
		{"an owner", true, nil, []string{"control.console", "snapshot.read", "backup.read", "user.read", "settings.password"},
			"[control.start control.stop control.restart activity.read]"},
		{"a member", false, []string{"control.console", "snapshot.create", "backup.create"}, []string{"snapshot.create", "backup.read"},
			"[control.console snapshot.read]"},
		{"a member, an unknown entry turns nothing off", false, []string{"control.start"}, []string{"", "control.fly"}, "[control.start]"},
	}
	for _, tc := range tests {
		if got := fmt.Sprint(Held(tc.owner, tc.stored, tc.denied)); got != tc.want {
			t.Errorf("%s: Held = %s, want %s", tc.name, got, tc.want)
		}
	}
}

func TestMayManageNeverTheOwner(t *testing.T) {
	t.Parallel()
	if MayManage(true, nil, nil, true) || MayManage(false, ps("user.delete"), nil, true) {
		t.Fatal("the owner must not be manageable")
	}
}

func TestDecide(t *testing.T) {
	t.Parallel()
	t0 := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	t1 := t0.Add(time.Hour)
	lost := func(outcome string) Record { // a container whose restore ended so waits for staff
		return Record{PveUID: "a", GuestFirstSeen: t0, GuestType: "lxc", RestoreFlagged: true, RestoreOutcome: outcome}
	}
	tests := []struct {
		name string
		rec  Record
		g    *Guest
		want Decision
	}{
		{"1 no vms row", Record{GuestType: "qemu"}, nil, Decision{State: Unavailable}},
		{"2 type differs", Record{GuestType: "qemu"}, &Guest{Type: "lxc"}, Decision{Detach: true, Rule: RuleTypeChanged}},
		{"3 uids differ", Record{PveUID: "a", GuestType: "qemu"}, &Guest{UID: "b", Type: "qemu"}, Decision{Detach: true, Rule: RuleUIDChanged}},
		{"3 uids differ, a VM's restore waits for staff", Record{PveUID: "a", GuestType: "qemu", RestoreFlagged: true, RestoreOutcome: "failed_unknown"}, &Guest{UID: "b", Type: "qemu"}, Decision{Detach: true, Rule: RuleUIDChanged}},
		{"still being restored: a temporary uid", Record{PveUID: "a", GuestType: "qemu"}, &Guest{UID: "b", Type: "qemu", Lock: "create"}, Decision{State: Unavailable}},
		{"still being restored: a temporary uid is not adopted", Record{GuestFirstSeen: t0, GuestType: "qemu"}, &Guest{UID: "b", CreatedAt: t0, Type: "qemu", Lock: "create"}, Decision{State: Unavailable}},
		{"being restored in place", Record{PveUID: "a", GuestFirstSeen: t0, GuestType: "qemu", RestoreOpen: true}, &Guest{UID: "a", CreatedAt: t0, Type: "qemu", Lock: "create"}, Decision{State: Available}},
		{"a container its restore removed, restored by staff", lost("failed_gone"), &Guest{UID: "a", CreatedAt: t0, Type: "lxc"}, Decision{State: Unavailable}},
		{"a container nothing is known of", lost("failed_unknown"), &Guest{UID: "a", CreatedAt: t0, Type: "lxc"}, Decision{State: Unavailable}},
		{"a container restored with other settings", lost("restored"), &Guest{UID: "a", CreatedAt: t0, Type: "lxc"}, Decision{State: Available}},
		{"another uid while a flag is up", lost("failed_locked"), &Guest{UID: "b", Type: "lxc"}, Decision{State: Unavailable}},
		{"another uid during a container's restore", Record{PveUID: "a", GuestType: "lxc", RestoreOpen: true}, &Guest{UID: "b", Type: "lxc"}, Decision{State: Unavailable}},
		{"another type during a container's restore", Record{PveUID: "a", GuestType: "lxc", RestoreOpen: true}, &Guest{UID: "a", Type: "qemu"}, Decision{State: Unavailable}},
		{"no uid yet during a container's restore", Record{PveUID: "a", GuestType: "lxc", RestoreOpen: true, ReviewNeeded: true}, &Guest{Type: "lxc"}, Decision{State: Unavailable}},
		{"4 review needed", Record{PveUID: "a", GuestType: "qemu", ReviewNeeded: true}, &Guest{UID: "a", Type: "qemu"}, Decision{State: ReviewNeeded}},
		{"5 uids equal", Record{PveUID: "a", GuestFirstSeen: t0, GuestType: "qemu"}, &Guest{UID: "a", CreatedAt: t0, Type: "qemu"}, Decision{State: Available}},
		{"5 uids equal, created_at moved", Record{PveUID: "a", GuestFirstSeen: t0, GuestType: "qemu"}, &Guest{UID: "a", CreatedAt: t1, Type: "qemu"}, Decision{State: Available, Reanchor: true}},
		{"6 adopt", Record{GuestFirstSeen: t0, GuestType: "qemu"}, &Guest{UID: "a", CreatedAt: t0, Type: "qemu"}, Decision{State: Available, AdoptUID: "a"}},
		{"6 no uid known yet", Record{GuestFirstSeen: t0, GuestType: "qemu"}, &Guest{CreatedAt: t0, Type: "qemu"}, Decision{State: Available}},
		{"6 created_at moved", Record{GuestFirstSeen: t0, GuestType: "qemu"}, &Guest{UID: "a", CreatedAt: t1, Type: "qemu"}, Decision{State: ReviewNeeded, MarkReview: true}},
		{"7 row uid blank, same age", Record{PveUID: "a", GuestFirstSeen: t0, GuestType: "qemu"}, &Guest{CreatedAt: t0, Type: "qemu"}, Decision{State: Unavailable}},
		{"7 row uid blank, other age", Record{PveUID: "a", GuestFirstSeen: t0, GuestType: "qemu"}, &Guest{CreatedAt: t1, Type: "qemu"}, Decision{State: Unavailable}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := Decide(tc.rec, tc.g); got != tc.want {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestAllow(t *testing.T) {
	t.Parallel()
	member := Access{Permissions: ps("control.start", "snapshot.read"), State: Available, loaded: true}
	owner := Access{IsOwner: true, Permissions: Held(true, nil, nil), State: Available, loaded: true}
	limited := Access{IsOwner: true, Permissions: Held(true, nil, []string{"snapshot.read"}), State: Available, loaded: true}
	with := func(a Access, s State, susp bool) Access { a.State, a.Suspended = s, susp; return a }
	tests := []struct {
		name string
		a    Access
		p    Permission
		want error
	}{
		{"member holds", member, ControlStart, nil},
		{"member lacks", member, ControlStop, ErrForbidden},
		{"implicit read", member, MachineRead, nil},
		{"owner holds all", owner, UserDelete, nil},
		{"owner, turned off by the provider", limited, SnapshotCreate, ErrForbidden},
		{"owner unknown permission", owner, Permission("control.fly"), ErrForbidden},
		{"owner machine.read", owner, MachineRead, nil},
		{"zero Access holds nothing", Access{IsOwner: true, State: Available}, MachineRead, ErrForbidden},
		{"suspended write", with(member, Available, true), ControlStart, ErrSuspended},
		{"suspended read", with(member, Available, true), SnapshotRead, nil},
		{"suspended backup read", with(owner, Available, true), BackupRead, nil},
		{"unavailable write", with(owner, Unavailable, false), ControlStop, ErrUnavailable},
		{"review needed write", with(owner, ReviewNeeded, false), ControlStop, ErrUnavailable},
		{"removing a person on a suspended, unavailable machine", with(owner, Unavailable, true), UserDelete, nil},
		{"unavailable read", with(owner, Unavailable, false), ActivityRead, nil},
		{"forbidden before suspended", with(member, Available, true), ControlStop, ErrForbidden},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := tc.a.Allow(tc.p); !errors.Is(got, tc.want) {
				t.Errorf("Allow = %v, want %v", got, tc.want)
			}
		})
	}
	if got := fmt.Sprint(owner.Effective()); got != fmt.Sprint(Checkbox()) {
		t.Errorf("owner Effective = %s", got)
	}
	if got := fmt.Sprint(member.Effective()); got != "[control.start snapshot.read]" {
		t.Errorf("member Effective = %s", got)
	}
	doubt := with(owner, ReviewNeeded, false)
	doubt.vm = &db.Vm{}
	if _, err := doubt.Guest(); !errors.Is(err, ErrUnavailable) {
		t.Errorf("Guest on an unconfirmed machine = %v", err)
	}
}

type fakeQ struct {
	access     db.GetPortalAccessRow
	accessErr  error
	vm         db.Vm
	vmErr      error
	effectErr  error
	detachRows int64
	calls      []string
	restore    *db.GetPortalRestoreStateRow // nil: the machine has had no restore
	restoreErr error
}

func (f *fakeQ) GetPortalRestoreState(context.Context, uuid.UUID) (db.GetPortalRestoreStateRow, error) {
	if f.restoreErr != nil {
		return db.GetPortalRestoreStateRow{}, f.restoreErr
	}
	if f.restore == nil {
		return db.GetPortalRestoreStateRow{}, pgx.ErrNoRows
	}
	return *f.restore, nil
}

func (f *fakeQ) GetPortalAccess(context.Context, db.GetPortalAccessParams) (db.GetPortalAccessRow, error) {
	return f.access, f.accessErr
}

func (f *fakeQ) GetVMByClusterAndVmid(context.Context, db.GetVMByClusterAndVmidParams) (db.Vm, error) {
	return f.vm, f.vmErr
}

func (f *fakeQ) effect(name string) (int64, error) {
	f.calls = append(f.calls, name)
	return 1, f.effectErr
}

func (f *fakeQ) AdoptPortalMachineUID(_ context.Context, a db.AdoptPortalMachineUIDParams) (int64, error) {
	return f.effect("adopt:" + a.PveUid + "@" + a.ExpectedFirstSeen.Format("15:04"))
}

func (f *fakeQ) ReanchorPortalMachineFirstSeen(_ context.Context, a db.ReanchorPortalMachineFirstSeenParams) (int64, error) {
	return f.effect("reanchor:" + a.ExpectedPveUid)
}

func (f *fakeQ) DetachPortalMachine(_ context.Context, a db.DetachPortalMachineParams) (int64, error) {
	_, err := f.effect("detach:" + a.ExpectedPveUid + "@" + a.ExpectedFirstSeen.Format("15:04"))
	return f.detachRows, err
}

func (f *fakeQ) MarkPortalMachineReviewNeeded(_ context.Context, a db.MarkPortalMachineReviewNeededParams) (int64, error) {
	return f.effect("review:" + a.ExpectedPveUid + "@" + a.ExpectedFirstSeen.Format("15:04"))
}

// Every gate, the console and the live socket read what Load gives: what the provider turned off
// is gone there already, for the owner and for a member who was given it.
func TestLoadLeavesOutWhatIsTurnedOff(t *testing.T) {
	t.Parallel()
	for _, owner := range []bool{true, false} {
		q := &fakeQ{access: db.GetPortalAccessRow{ID: uuid.New(), GuestType: "qemu", IsOwner: owner,
			MemberPermissions: []string{"snapshot.create", "control.start"}, DeniedPermissions: []string{"snapshot.create"}},
			vm: db.Vm{Type: "qemu"}}
		a, err := Load(context.Background(), q, uuid.New(), uuid.New())
		if err != nil || a.Holds(SnapshotCreate) || slices.Contains(a.Effective(), SnapshotCreate) || !a.Holds(ControlStart) {
			t.Errorf("owner %v: %v, holds %v; want no snapshot.create and control.start", owner, err, a.Effective())
		}
	}
}

func TestLoad(t *testing.T) {
	t.Parallel()
	t0 := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	boom := errors.New("boom")
	base := func() *fakeQ {
		return &fakeQ{
			detachRows: 1,
			access: db.GetPortalAccessRow{
				ID: uuid.New(), Vmid: 100, GuestType: "qemu", GuestFirstSeen: t0,
				IsOwner: false, MemberPermissions: []string{"snapshot.delete", "bogus", "control.start"},
				SnapshotLimit: 5, MemorySnapshots: true,
			},
			vm: db.Vm{Vmid: 100, Type: "qemu", CreatedAt: t0},
		}
	}
	tests := []struct {
		name      string
		mod       func(*fakeQ)
		wantErr   error
		wantState State
		wantCalls string
	}{
		{"adopts the uid", func(f *fakeQ) { f.vm.Uid = "u1" }, nil, Available, "[adopt:u1@03:04]"},
		{"reanchors", func(f *fakeQ) { f.access.PveUid, f.vm.Uid, f.vm.CreatedAt = "u1", "u1", t0.Add(time.Hour) }, nil, Available, "[reanchor:u1]"},
		{"marks review", func(f *fakeQ) { f.vm.CreatedAt = t0.Add(time.Hour) }, nil, ReviewNeeded, "[review:@03:04]"},
		{"detaches on a different guest", func(f *fakeQ) { f.access.PveUid, f.vm.Uid = "u1", "u2" }, ErrDetached, "", "[detach:u1@03:04]"},
		{"leaves a container that is being restored", func(f *fakeQ) {
			f.access.PveUid, f.vm.Uid, f.access.GuestType, f.vm.Type = "u1", "u2", "lxc", "lxc"
			f.restore = &db.GetPortalRestoreStateRow{State: "running", IsOpen: true}
		}, nil, Unavailable, "[]"},
		{"leaves a container staff restored, whoever owned it when its restore failed", func(f *fakeQ) {
			f.access.PveUid, f.vm.Uid, f.access.GuestType, f.vm.Type = "u1", "u1", "lxc", "lxc"
			f.access.RestoreAttentionAt = pgtype.Timestamptz{Time: t0, Valid: true}
			f.restore = &db.GetPortalRestoreStateRow{State: "failed", Outcome: "failed_gone", FormerOwners: true}
		}, nil, Unavailable, "[]"},
		{"leaves a guest whose lock says it is being restored", func(f *fakeQ) { f.access.PveUid, f.vm.Uid, f.vm.LockState = "u1", "u2", "create" }, nil, Unavailable, "[]"},
		{"already detached by another request", func(f *fakeQ) { f.access.PveUid, f.vm.Uid, f.detachRows = "u1", "u2", 0 }, ErrNoAccess, "", "[detach:u1@03:04]"},
		{"row uid blanked", func(f *fakeQ) { f.access.PveUid = "u1" }, nil, Unavailable, "[]"},
		{"no vms row", func(f *fakeQ) { f.vmErr = pgx.ErrNoRows }, nil, Unavailable, "[]"},
		{"no access row", func(f *fakeQ) { f.accessErr = pgx.ErrNoRows }, ErrNoAccess, "", "[]"},
		{"access query error", func(f *fakeQ) { f.accessErr = boom }, boom, "", "[]"},
		{"guest query error", func(f *fakeQ) { f.vmErr = boom }, boom, "", "[]"},
		{"side effect error", func(f *fakeQ) { f.vm.Uid, f.effectErr = "u1", boom }, boom, "", "[adopt:u1@03:04]"},
		{"restore state error", func(f *fakeQ) { f.vm.Uid, f.access.PveUid, f.restoreErr = "u1", "u1", boom }, boom, "", "[]"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := base()
			tc.mod(f)
			a, err := Load(context.Background(), f, uuid.New(), f.access.ID)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("err = %v, want %v", err, tc.wantErr)
				}
				if tc.wantErr == boom && errors.Is(err, ErrNoAccess) {
					t.Fatal("a query error must not read as no access")
				}
				if tc.name == "already detached by another request" && errors.Is(err, ErrDetached) {
					t.Fatal("only the request that detached gets ErrDetached")
				}
				var de *DetachedError
				if tc.wantErr == ErrDetached && (!errors.As(err, &de) || de.Rule != RuleUIDChanged || de.OldUID != "u1" || de.NewUID != "u2" ||
					de.ClusterID != f.access.ClusterID || de.Vmid != 100 || !errors.Is(err, ErrNoAccess)) {
					t.Fatalf("detach error = %#v, want the uid rule, u1 to u2, the record's cluster and vmid", de)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if got := fmt.Sprint(f.calls); got != tc.wantCalls {
				t.Errorf("calls = %s, want %s", got, tc.wantCalls)
			}
			if tc.wantErr != nil {
				return
			}
			if a.State != tc.wantState {
				t.Errorf("state = %s, want %s", a.State, tc.wantState)
			}
			if _, gerr := a.Guest(); (gerr == nil) != (tc.wantState == Available) {
				t.Errorf("Guest err = %v in state %s", gerr, a.State)
			}
			if got := fmt.Sprint(a.Permissions); got != "[control.start snapshot.read snapshot.delete]" {
				t.Errorf("permissions = %s", got)
			}
			if a.SnapshotLimit != 5 || !a.MemorySnapshots {
				t.Errorf("snapshot limit = %d, memory = %v, want the record's 5 and true", a.SnapshotLimit, a.MemorySnapshots)
			}
		})
	}
}

// A machine's open restore, and its limit, come with its access: the busy checks read them there.
func TestLoadCarriesTheRestore(t *testing.T) {
	t.Parallel()
	t0 := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, tc := range []struct {
		name     string
		restore  *db.GetPortalRestoreStateRow
		wantOpen bool
		wantNil  bool
	}{
		{"none", nil, false, true},
		{"open", &db.GetPortalRestoreStateRow{State: "running", IsOpen: true, CreatedAt: t0}, true, false},
		{"latest, ended", &db.GetPortalRestoreStateRow{State: "done", Outcome: "restored", CreatedAt: t0}, false, false},
		{"an earlier owner's", &db.GetPortalRestoreStateRow{State: "done", Outcome: "restored", FormerOwners: true}, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := &fakeQ{
				access:  db.GetPortalAccessRow{ID: uuid.New(), Vmid: 100, GuestType: "qemu", GuestFirstSeen: t0, PveUid: "u1", RestoreLimit: 4},
				vm:      db.Vm{Vmid: 100, Type: "qemu", CreatedAt: t0, Uid: "u1"},
				restore: tc.restore,
			}
			a, err := Load(context.Background(), f, uuid.New(), f.access.ID)
			if err != nil {
				t.Fatal(err)
			}
			if a.RestoreLimit != 4 || a.RestoreOpen() != tc.wantOpen || (a.Restore == nil) != tc.wantNil {
				t.Errorf("limit %d, open %v, restore %+v; want 4, open %v, nil %v", a.RestoreLimit, a.RestoreOpen(), a.Restore, tc.wantOpen, tc.wantNil)
			}
		})
	}
}

type fakeSettings struct {
	val json.RawMessage
	err error
	got db.GetSettingParams
}

func (f *fakeSettings) GetSetting(_ context.Context, a db.GetSettingParams) (db.Setting, error) {
	f.got = a
	if f.err != nil {
		return db.Setting{}, f.err
	}
	if f.val == nil {
		return db.Setting{}, pgx.ErrNoRows
	}
	return db.Setting{Value: f.val}, nil
}

// global reads the shared row whatever scope its caller built.
func TestGlobalReadsTheSharedScopeOnly(t *testing.T) {
	t.Parallel()
	f := &fakeSettings{}
	_, _, _ = global(context.Background(), f, db.GetSettingParams{Key: KeyEnabled, Scope: "user", ScopeID: pgtype.UUID{Bytes: uuid.New(), Valid: true}})
	if f.got.Scope != "global" || f.got.ScopeID.Valid {
		t.Errorf("read scope %q scope_id valid %v, want global and NULL", f.got.Scope, f.got.ScopeID.Valid)
	}
}

func TestEnabled(t *testing.T) {
	t.Parallel()
	boom := errors.New("boom")
	tests := []struct {
		name    string
		f       fakeSettings
		want    bool
		wantErr bool
	}{
		{"unset", fakeSettings{}, false, false},
		{"true", fakeSettings{val: json.RawMessage(`true`)}, true, false},
		{"false", fakeSettings{val: json.RawMessage(`false`)}, false, false},
		{"string true is not a boolean", fakeSettings{val: json.RawMessage(`"true"`)}, false, false},
		{"query error", fakeSettings{err: boom}, false, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := Enabled(context.Background(), &tc.f)
			if (err != nil) != tc.wantErr || got != tc.want {
				t.Fatalf("got %v, %v; want %v, err %v", got, err, tc.want, tc.wantErr)
			}
			if tc.f.got.Key != KeyEnabled || tc.f.got.Scope != "global" || tc.f.got.ScopeID != (pgtype.UUID{}) {
				t.Errorf("read %+v", tc.f.got)
			}
		})
	}
}

func TestLoadDefaults(t *testing.T) {
	t.Parallel()
	def := Defaults{SnapshotLimit: 3, PeopleLimit: 5, MinFreePct: 15, InviteDays: 7, RestoreLimit: 3, RestoreConcurrency: 2, BackupLimit: 3, BackupConcurrency: 2}
	tests := []struct {
		name string
		val  string
		want Defaults
	}{
		{"unset", "", def},
		{"not an object", `[1]`, def},
		{"all null", `{"snapshot_limit":null,"memory_snapshots":null,"min_free_pct":null,"invite_days":null}`, def},
		{"partial override", `{"snapshot_limit":5,"memory_snapshots":true}`, Defaults{5, 5, true, 15, 7, 3, 2, 0, 3, 2, nil}},
		{"out of range falls back", `{"snapshot_limit":-1,"people_limit":21,"min_free_pct":100,"invite_days":0}`, def},
		{"wrong type falls back", `{"snapshot_limit":"5","people_limit":"9","invite_days":2.5,"memory_snapshots":1}`, def},
		{"zero limit is valid", `{"snapshot_limit":0,"people_limit":0}`, Defaults{0, 0, false, 15, 7, 3, 2, 0, 3, 2, nil}},
		{"people limit in range", `{"people_limit":20}`, Defaults{3, 20, false, 15, 7, 3, 2, 0, 3, 2, nil}},
		{"restore values read", `{"restore_limit":0,"restore_concurrency":10,"restore_bwlimit":4096}`, Defaults{3, 5, false, 15, 7, 0, 10, 4096, 3, 2, nil}},
		{"backup values read", `{"backup_limit":20,"backup_concurrency":10}`, Defaults{3, 5, false, 15, 7, 3, 2, 0, 20, 10, nil}},
		{"what is off is read and closed", `{"denied_permissions":["user.read"]}`, Defaults{3, 5, false, 15, 7, 3, 2, 0, 3, 2, ps("user.read", "user.create", "user.update", "user.delete")}},
		{"an unknown permission falls back", `{"denied_permissions":["user.read","x"]}`, def},
		{"backup values out of range fall back", `{"backup_limit":21,"backup_concurrency":0}`, def},
		{"restore values out of range fall back", `{"restore_limit":11,"restore_concurrency":0,"restore_bwlimit":-1}`, def},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := &fakeSettings{}
			if tc.val != "" {
				f.val = json.RawMessage(tc.val)
			}
			got, err := LoadDefaults(context.Background(), f)
			if err != nil || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %+v, %v; want %+v", got, err, tc.want)
			}
		})
	}
	if _, err := LoadDefaults(context.Background(), &fakeSettings{err: errors.New("boom")}); err == nil {
		t.Fatal("a query error must be returned")
	}
}

// Only tests may import the portal's test directory: production code that did would ship its
// fake, and with it the AdmitAny switch.
func TestGuard_NoProductionImportOfPortaltest(t *testing.T) {
	t.Parallel()
	const target = `"github.com/bigjakk/nexara/internal/portal/portaltest"`
	seen := 0
	for _, dir := range []string{"cmd", "internal", "pkg"} {
		err := filepath.WalkDir(filepath.Join("..", "..", dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			seen++
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			f, err := parser.ParseFile(token.NewFileSet(), path, raw, parser.ImportsOnly)
			if err != nil {
				return err
			}
			for _, imp := range f.Imports {
				if imp.Path.Value == target && !strings.Contains(filepath.ToSlash(path), "/internal/portal/portaltest/") {
					t.Errorf("%s imports portaltest: only a _test.go file may", path)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if seen < 200 {
		t.Errorf("saw only %d production files: the guard is not looking at the tree", seen)
	}
}
