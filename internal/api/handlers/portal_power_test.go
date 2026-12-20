package handlers

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/portal"
	"github.com/bigjakk/nexara/internal/portal/portaltest"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// What a portal request means for a guest in each state, decided before Proxmox is asked.
func TestPortalPowerPlan(t *testing.T) {
	t.Parallel()
	vm := func(status, lock string) db.Vm { return db.Vm{Type: "qemu", Status: status, LockState: lock} }
	ct := func(status string) db.Vm { return db.Vm{Type: "lxc", Status: status} }
	tests := []struct {
		name   string
		guest  db.Vm
		op     string
		flag   bool
		action string
		slug   string
	}{
		{"start a stopped VM", vm("stopped", ""), portalOpStart, false, "start", ""},
		{"start a paused VM resumes it", vm("suspended", ""), portalOpStart, false, "resume", ""},
		{"start a hibernated VM", vm("stopped", "suspended"), portalOpStart, false, "start", ""},
		{"start a running VM", vm("running", ""), portalOpStart, false, "", "already_running"},
		{"start a suspended container afresh", ct("suspended"), portalOpStart, true, "start", ""},
		{"start a VM afresh", vm("suspended", ""), portalOpStart, true, "", "not_supported"},
		{"stop shuts down", vm("running", ""), portalOpStop, false, "shutdown", ""},
		{"stop with force switches off", vm("running", ""), portalOpStop, true, "stop", ""},
		{"stop a stopped VM", vm("stopped", ""), portalOpStop, false, "", "already_stopped"},
		{"restart reboots", vm("running", ""), portalOpRestart, false, "reboot", ""},
		{"restart hard resets a VM", vm("running", ""), portalOpRestart, true, "reset", ""},
		{"shutdown a paused VM", vm("suspended", ""), portalOpStop, false, "", "machine_paused"},
		{"force off a paused VM", vm("suspended", ""), portalOpStop, true, "stop", ""},
		{"reboot a paused VM", vm("suspended", ""), portalOpRestart, false, "", "machine_paused"},
		{"restart a stopped VM", vm("stopped", ""), portalOpRestart, false, "", "already_stopped"},
		{"restart hard a container", ct("running"), portalOpRestart, true, "", "not_supported"},
		{"restart a container", ct("running"), portalOpRestart, false, "reboot", ""},
		{"switch off a suspended container", ct("suspended"), portalOpStop, true, "", "already_stopped"},
		{"a template", db.Vm{Type: "qemu", Status: "stopped", Template: true}, portalOpStart, false, "", "not_supported"},
		{"a held lock", vm("running", "backup"), portalOpStop, false, "", "machine_busy"},
		{"a hibernated container is a held lock", db.Vm{Type: "lxc", Status: "stopped", LockState: "suspended"}, portalOpStart, false, "", "machine_busy"},
		{"a status that is neither", vm("unknown", ""), portalOpStart, false, "", "machine_busy"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			action, err := portalPowerPlan(tc.guest, tc.op, tc.flag)
			var named interface{ ErrorSlug() string }
			slug := ""
			if errors.As(err, &named) {
				slug = named.ErrorSlug()
			}
			if action != tc.action || slug != tc.slug || (tc.slug == "") != (err == nil) {
				t.Errorf("= %q, %v (slug %q), want %q, slug %q", action, err, slug, tc.action, tc.slug)
			}
		})
	}
}

type fakeGuestBackend struct {
	actions []string
	powers  []proxmox.VMPowerParams
	powErr  error
	busy    bool // a power task of the guest is running
	pending bool // a shutdown of the guest is running
	older   bool // the guest's node is known to be older than the overrule option
	busyErr error
	live    *proxmox.GuestState // the node's state; nil: the stored row's
	liveErr error

	ifaces    portalGuestInterfaces
	ifaceErr  error
	ifaceRead int
	deadline  time.Duration // the budget the interfaces read was given
}

func (f *fakeGuestBackend) Power(_ fiber.Ctx, g db.Vm, action string, p proxmox.VMPowerParams) error {
	if p.OverruleShutdown && g.HaState != "" { // as qemu-server and pve-container refuse it
		return errors.New("not applicable for HA resources")
	}
	f.actions = append(f.actions, action)
	f.powers = append(f.powers, p)
	return f.powErr
}

func (f *fakeGuestBackend) PowerInFlight(_ context.Context, _ db.Vm, ignoreShutdown bool) (bool, error) {
	return f.busy || f.pending && !ignoreShutdown, f.busyErr
}

func (f *fakeGuestBackend) CanOverruleShutdown(fiber.Ctx, db.Vm) (bool, error) { return !f.older, nil }

func (f *fakeGuestBackend) LiveState(_ fiber.Ctx, g db.Vm) (proxmox.GuestState, error) {
	if f.live != nil {
		return *f.live, f.liveErr
	}
	return proxmox.GuestState{Status: g.Status, Lock: g.LockState}, f.liveErr
}

func (f *fakeGuestBackend) Interfaces(ctx context.Context, _ fiber.Ctx, _ uuid.UUID, _ db.Vm) (portalGuestInterfaces, error) {
	f.ifaceRead++
	if d, ok := ctx.Deadline(); ok {
		f.deadline = time.Until(d)
	}
	return f.ifaces, f.ifaceErr
}

// portalPowerApp mounts the power and addresses routes behind the real gate, the way the registry does.
func portalPowerApp(t *testing.T, f *portaltest.Directory, b PortalGuestBackend) *fiber.App {
	t.Helper()
	app := fiber.New(fiber.Config{ErrorHandler: portalErrorHandler})
	app.Use(func(c fiber.Ctx) error {
		c.Locals(LocalsAuthMethod, AuthMethodSession)
		c.Locals("user_id", uuid.New())
		c.Locals(LocalsPortalLoader, PortalDirectory(f))
		return c.Next()
	})
	h := &PortalPowerHandler{backend: b}
	props := func() apischema.Properties {
		return apischema.Properties{
			"machine_id": {Type: apischema.String, Format: "uuid", Source: apischema.SourcePath},
			"fresh":      {Type: apischema.Boolean, Optional: true},
			"force":      {Type: apischema.Boolean, Optional: true},
			"hard":       {Type: apischema.Boolean, Optional: true},
		}
	}
	mount := func(method, suffix string, perm portal.Permission, fn func(fiber.Ctx, *apischema.Params) error) {
		app.Add([]string{method}, "/portal/machines/:machine_id"+suffix, RequirePortalPermission(perm),
			withRequestParams(t, props(), []string{"machine_id"}, fn))
	}
	mount("GET", "/addresses", portal.MachineRead, h.Addresses)
	mount("POST", "/power/start", portal.ControlStart, h.Start)
	mount("POST", "/power/stop", portal.ControlStop, h.Stop)
	mount("POST", "/power/restart", portal.ControlRestart, h.Restart)
	return app
}

func portalPost(t *testing.T, app *fiber.App, target, body string) (int, string) {
	t.Helper()
	req := httptest.NewRequest("POST", target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("POST %s: %v", target, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(raw)
}

// Each power route: the gate's answers, the action the request body picks, and the one fixed body
// back: whatever Proxmox says on a failure never reaches the caller.
func TestPortalPowerRoutes(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		path   string
		body   string
		setup  func(m *portaltest.Machine)
		status int
		slug   string
		want   []string // the actions sent to Proxmox
		fail   error
	}{
		{"start", "start", ``, func(m *portaltest.Machine) { m.VM.Status = "stopped" }, 202, "", []string{"start"}, nil},
		{"stop", "stop", `{}`, nil, 202, "", []string{"shutdown"}, nil},
		{"stop with force", "stop", `{"force": true}`, nil, 202, "", []string{"stop"}, nil},
		{"restart hard", "restart", `{"hard": true}`, nil, 202, "", []string{"reset"}, nil},
		{"already running", "start", ``, nil, 409, "already_running", nil, nil},
		{"a member without the permission", "stop", ``, func(m *portaltest.Machine) {
			m.Row.IsOwner, m.Row.MemberPermissions = false, []string{string(portal.ControlStart)}
		}, 403, "", nil, nil},
		{"suspended", "stop", ``, func(m *portaltest.Machine) {
			m.Row.SuspendedAt = pgtype.Timestamptz{Time: portaltest.T0, Valid: true}
		}, 409, "machine_suspended", nil, nil},
		{"no guest", "stop", ``, func(m *portaltest.Machine) { m.VM = nil }, 409, "machine_unavailable", nil, nil},
		{"a restore needs the provider", "start", ``, func(m *portaltest.Machine) {
			m.VM.Status = "stopped"
			m.Row.RestoreAttentionAt = pgtype.Timestamptz{Time: portaltest.T0, Valid: true}
			m.Restore = &db.GetPortalRestoreStateRow{State: "failed", Outcome: "finalize_failed"}
		}, 409, "needs_provider", nil, nil},
		{"a flagged failed-empty machine whose firewall was not verified", "start", ``, func(m *portaltest.Machine) {
			m.VM.Status = "stopped"
			m.Row.RestoreAttentionAt = pgtype.Timestamptz{Time: portaltest.T0, Valid: true}
			m.Restore = &db.GetPortalRestoreStateRow{State: "failed", Outcome: "failed_empty"}
		}, 409, "needs_provider", nil, nil},
		{"a flagged machine whose restore only failed empty", "start", ``, func(m *portaltest.Machine) {
			m.VM.Status = "stopped"
			m.Row.RestoreAttentionAt = pgtype.Timestamptz{Time: portaltest.T0, Valid: true}
			m.Restore = &db.GetPortalRestoreStateRow{State: "failed", Outcome: "failed_empty", FirewallOk: true}
		}, 202, "", []string{"start"}, nil},
		{"a restore is open", "stop", ``, func(m *portaltest.Machine) { m.Restore = openRestoreRow() }, 409, "restore_running", nil, nil},
		{"a power task is still running", "restart", ``, func(m *portaltest.Machine) {}, 409, "machine_busy", nil, nil},
		{"proxmox refuses", "stop", ``, nil, 502, "power_failed", []string{"shutdown"},
			errors.New("500 on pve-01 192.0.2.5: UPID:pve-01:0000A1B2 token secret")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := &portaltest.Directory{On: true}
			id, m := f.Add()
			if tc.setup != nil {
				tc.setup(m)
			}
			b := &fakeGuestBackend{powErr: tc.fail, busy: tc.name == "a power task is still running"}
			status, raw := portalPost(t, portalPowerApp(t, f, b), "/portal/machines/"+id.String()+"/power/"+tc.path, tc.body)
			if status != tc.status || !strings.Contains(raw, `"slug":"`+tc.slug+`"`) && tc.slug != "" {
				t.Fatalf("status %d (%s), want %d slug %q", status, raw, tc.status, tc.slug)
			}
			if !slices.Equal(b.actions, tc.want) {
				t.Errorf("sent %v to Proxmox, want %v", b.actions, tc.want)
			}
			if len(b.powers) > 0 && b.powers[0] != (proxmox.VMPowerParams{OverruleShutdown: false}) {
				t.Errorf("options sent: %+v, want none: the fixture guest is HA-managed", b.powers[0])
			}
			if status == 202 && raw != `{"status":"requested"}` {
				t.Errorf("body = %s, want only the status", raw)
			}
			for _, leak := range []string{"UPID", "pve-01", "192.0.2.5", "secret", "upid"} {
				if strings.Contains(raw, leak) {
					t.Errorf("body %s carries %q", raw, leak)
				}
			}
		})
	}
}

// A force off ends a shutdown the machine ignores: it is not held back by that shutdown and
// overrules it, where the node knows how; any other running power task still holds it.
func TestPortalForceOffDuringAShutdown(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		back     fakeGuestBackend
		status   int
		overrule bool
		ha       bool
	}{
		{"a pending shutdown", fakeGuestBackend{pending: true}, 202, true, false},
		{"a pending shutdown on a node known older", fakeGuestBackend{pending: true, older: true}, 409, false, false},
		{"a pending start or reboot", fakeGuestBackend{busy: true}, 409, false, false},
		{"an HA guest with nothing pending", fakeGuestBackend{}, 202, false, true},
		{"an HA guest with a pending shutdown", fakeGuestBackend{pending: true}, 409, false, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := &portaltest.Directory{On: true}
			id, m := f.Add()
			if !tc.ha {
				m.VM.HaState = ""
			}
			b := tc.back
			status, raw := portalPost(t, portalPowerApp(t, f, &b), "/portal/machines/"+id.String()+"/power/stop", `{"force": true}`)
			if status != tc.status || (tc.status == 409 && !strings.Contains(raw, `"slug":"machine_busy"`)) {
				t.Fatalf("status %d (%s), want %d", status, raw, tc.status)
			}
			if tc.status == 202 && (len(b.powers) != 1 || b.powers[0].OverruleShutdown != tc.overrule) {
				t.Errorf("sent %+v, want overrule_shutdown %v", b.powers, tc.overrule)
			}
		})
	}
}

// A refusal on the stored state is decided again on the node's, which the row trails by up to a
// poll: a Stop seconds after a Start still finds "stopped", a backup just ended still holds its lock.
// A node that can't be read leaves the refusal.
func TestPortalPowerChecksAStateRefusalOnTheNode(t *testing.T) {
	t.Parallel()
	running, stopped := proxmox.GuestState{Status: "running"}, proxmox.GuestState{Status: "stopped"}
	tests := []struct {
		name               string
		kind, status, lock string // the stored row's; kind "" keeps the machine's
		back               fakeGuestBackend
		route              string
		code               int
		slug               string
		want               []string
	}{
		{"the row trails the node", "", "stopped", "", fakeGuestBackend{live: &running}, "stop", 202, "", []string{"shutdown"}},
		{"the row still holds a lock", "", "running", "backup", fakeGuestBackend{live: &running}, "stop", 202, "", []string{"shutdown"}},
		{"the node can't be read", "", "stopped", "", fakeGuestBackend{live: &running, liveErr: errors.New("pve-01 timed out")},
			"stop", 409, "already_stopped", nil},
		// The node lists a suspended container stopped: Start still resumes it.
		{"a suspended container the node lists stopped", "lxc", "suspended", "backup", fakeGuestBackend{live: &stopped},
			"start", 202, "", []string{"resume"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := &portaltest.Directory{On: true}
			id, m := f.Add()
			m.VM.Status, m.VM.LockState = tc.status, tc.lock
			if tc.kind != "" {
				m.VM.Type, m.Row.GuestType = tc.kind, tc.kind
			}
			b := tc.back
			status, raw := portalPost(t, portalPowerApp(t, f, &b), "/portal/machines/"+id.String()+"/power/"+tc.route, `{}`)
			if status != tc.code || !strings.Contains(raw, `"slug":"`+tc.slug+`"`) && tc.slug != "" || !slices.Equal(b.actions, tc.want) {
				t.Fatalf("= %d %s, sent %v; want %d %q, %v", status, raw, b.actions, tc.code, tc.slug, tc.want)
			}
		})
	}
}

func TestPortalAddresses(t *testing.T) {
	t.Parallel()
	iface := func(name string, addrs ...string) proxmox.GuestNetworkInterface {
		in := proxmox.GuestNetworkInterface{Name: name}
		for _, a := range addrs {
			in.IPAddresses = append(in.IPAddresses, proxmox.GuestIPAddress{IPAddress: a})
		}
		return in
	}
	tests := []struct {
		name  string
		setup func(m *portaltest.Machine)
		back  fakeGuestBackend
		want  string
		reads int
	}{
		{"loopback and link-local are left out", nil, fakeGuestBackend{ifaces: portalGuestInterfaces{Running: true, Interfaces: []proxmox.GuestNetworkInterface{
			iface("lo", "127.0.0.1", "::1"),
			iface("eth0", "192.0.2.10", "fe80::1", "169.254.1.5", "2001:db8::10"),
		}}}, `{"addresses":[{"name":"eth0","ipv4":["192.0.2.10"],"ipv6":["2001:db8::10"]}],"available":true}`, 1},
		{"no usable address is an empty list", nil, fakeGuestBackend{ifaces: portalGuestInterfaces{Running: true}},
			`{"addresses":[],"available":true}`, 1},
		{"the agent does not answer", nil, fakeGuestBackend{}, `{"available":false,"reason":"agent_not_running"}`, 1},
		{"the read fails", nil, fakeGuestBackend{ifaceErr: errors.New("pve-01 said no")}, `{"available":false,"reason":"unavailable"}`, 1},
		{"a stopped machine is not asked", func(m *portaltest.Machine) { m.VM.Status = "stopped" }, fakeGuestBackend{},
			`{"available":false,"reason":"unavailable"}`, 0},
		{"an unavailable machine is not asked", func(m *portaltest.Machine) { m.VM = nil }, fakeGuestBackend{},
			`{"available":false,"reason":"unavailable"}`, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := &portaltest.Directory{On: true}
			id, m := f.Add()
			if tc.setup != nil {
				tc.setup(m)
			}
			b := tc.back
			status, body, raw := portalGet(t, portalPowerApp(t, f, &b), "/portal/machines/"+id.String()+"/addresses")
			if status != 200 || raw != tc.want {
				t.Fatalf("= %d %s (%v), want %s", status, raw, body, tc.want)
			}
			if b.ifaceRead != tc.reads {
				t.Errorf("guest read %d times, want %d", b.ifaceRead, tc.reads)
			}
			if tc.reads > 0 && (b.deadline <= 0 || b.deadline > portalAddressBudget) {
				t.Errorf("the read was given %v, want a deadline within %v", b.deadline, portalAddressBudget)
			}
		})
	}
}

// What a guest says is bounded before it reaches a person: interfaces, addresses and a name's bytes.
func TestPortalAddressesAreBounded(t *testing.T) {
	t.Parallel()
	var ifaces []proxmox.GuestNetworkInterface
	for i := range 2 * portalMaxInterfaces {
		in := proxmox.GuestNetworkInterface{Name: strings.Repeat("é", 100)}
		for j := range 2 * portalMaxAddresses {
			in.IPAddresses = append(in.IPAddresses, proxmox.GuestIPAddress{IPAddress: "192.0.2." + strconv.Itoa(j%250+1)})
		}
		if i == 0 {
			ifaces = append(ifaces, in)
		}
		ifaces = append(ifaces, in)
	}
	got := portalAddresses(ifaces)
	if len(got) != portalMaxInterfaces || len(got[0].IPv4) != portalMaxAddresses || len(got[0].Name) > portalMaxNameBytes || !utf8.ValidString(got[0].Name) {
		t.Errorf("kept %d interfaces, %d addresses, a name of %d bytes (valid %v), want %d, %d, at most %d",
			len(got), len(got[0].IPv4), len(got[0].Name), utf8.ValidString(got[0].Name), portalMaxInterfaces, portalMaxAddresses, portalMaxNameBytes)
	}
}

// The interface read the portal makes is ONE agent call, shared by every request for the guest
// while it runs or kept for portalAddressTTL, and an answer over the cap is an error.
func TestPortalInterfaceReadIsSharedKeptAndCapped(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	paths := map[string]int{}
	body := `{"data":{"result":[{"name":"eth0","ip-addresses":[{"ip-address":"192.0.2.10","ip-address-type":"ipv4","prefix":24}]}]}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths[r.URL.Path]++
		mu.Unlock()
		if strings.Contains(r.URL.Path, "/qemu/200/") { // the oversized guest
			_, _ = w.Write([]byte(`{"data":{"result":[{"name":"` + strings.Repeat("x", portalAddressMaxBody) + `"}]}}`))
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	px, err := proxmox.NewClient(proxmox.ClientConfig{BaseURL: srv.URL, TokenID: "user@pam!test", TokenSecret: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	b := &portalGuestBackend{}
	const callers = 8
	var wg sync.WaitGroup
	for range callers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := b.sharedRead(context.Background(), "cluster/100", px, "pve-01", 100, false)
			if err != nil || !res.Running || len(res.Interfaces) != 1 {
				t.Errorf("read = %+v, %v", res, err)
			}
		}()
	}
	wg.Wait()
	for range callers { // and later ones, inside the TTL, are answered from what was kept
		if _, err := b.sharedRead(context.Background(), "cluster/100", px, "pve-01", 100, false); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok := b.cachedAnswer("cluster/100"); !ok {
		t.Error("the answer was not kept")
	}
	mu.Lock()
	if len(paths) != 1 || paths["/api2/json/nodes/pve-01/qemu/100/agent/network-get-interfaces"] != 1 {
		t.Errorf("proxmox saw %v, want one network-get-interfaces call and nothing else", paths)
	}
	mu.Unlock()
	for range 2 { // the second is the kept failure: the oversized agent is not read again
		if _, err := b.sharedRead(context.Background(), "cluster/200", px, "pve-01", 200, false); err == nil {
			t.Error("an answer over the cap was accepted")
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if n := paths["/api2/json/nodes/pve-01/qemu/200/agent/network-get-interfaces"]; n != 1 {
		t.Errorf("the failing guest was read %d times, want once", n)
	}
}

// A read and its kept answer belong to the machine and the guest's identity: a guest
// re-created on the same VMID is another.
func TestPortalInterfacesKeyFollowsTheGuest(t *testing.T) {
	t.Parallel()
	machine := uuid.New()
	first := db.Vm{ID: uuid.New(), ClusterID: uuid.New(), Vmid: 100, Uid: "uid-1"}
	recreated := first
	recreated.ID, recreated.Uid = uuid.New(), "uid-2"
	if portalInterfacesKey(machine, first) == portalInterfacesKey(machine, recreated) {
		t.Error("a guest re-created on the VMID shares the first one's key")
	}
	if portalInterfacesKey(machine, first) == portalInterfacesKey(uuid.New(), first) {
		t.Error("two machines share a key")
	}
}

// Check and dispatch are one step per guest: parallel requests cannot all pass the busy
// check before the first one's task exists.
func TestPortalPowerRequestsForOneGuestAreSerialized(t *testing.T) {
	t.Parallel()
	f := &portaltest.Directory{On: true}
	id, _ := f.Add()
	b := &serialBackend{}
	app := portalPowerApp(t, f, b)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			portalPost(t, app, "/portal/machines/"+id.String()+"/power/stop", ``)
		}()
	}
	wg.Wait()
	if b.sent.Load() != 1 {
		t.Errorf("%d power requests were sent for one guest, want 1", b.sent.Load())
	}
}

// A guest's lock lives only while a request holds or waits for it: one kept per guest ever
// powered was a slow leak. A waiter keeps it, so a newcomer queues behind the waiter.
func TestGuestLocksForgetAGuestNobodyHolds(t *testing.T) {
	t.Parallel()
	var g guestLocks
	read := func(id uuid.UUID) (kept, refs int) {
		g.mu.Lock()
		defer g.mu.Unlock()
		if l := g.m[id]; l != nil {
			refs = l.refs
		}
		return len(g.m), refs
	}
	id := uuid.New()
	releaseA := g.lock(id)
	g.lock(uuid.New())()
	waiter := make(chan func())
	go func() { waiter <- g.lock(id) }()
	deadline := time.Now().Add(10 * time.Second) // generous: a refcount bug fails here rather than hanging
	for _, refs := read(id); refs < 2; _, refs = read(id) {
		if time.Now().After(deadline) {
			t.Fatal("the waiter never queued for the lock")
		}
		runtime.Gosched()
	}
	releaseA()
	releaseB := <-waiter
	if kept, _ := read(id); kept != 1 {
		t.Errorf("%d locks kept with one held, want 1", kept)
	}
	releaseB()
	if kept, _ := read(id); kept != 0 {
		t.Errorf("%d locks kept with none held, want 0", kept)
	}
}

// serialBackend answers busy once a power request was sent, as task_history would, and
// yields between the check and the answer so an unserialized caller passes alongside.
type serialBackend struct {
	fakeGuestBackend
	sent atomic.Int32
}

func (b *serialBackend) PowerInFlight(context.Context, db.Vm, bool) (bool, error) {
	busy := b.sent.Load() > 0
	for range 100 {
		runtime.Gosched()
	}
	return busy, nil
}

func (b *serialBackend) Power(_ fiber.Ctx, _ db.Vm, _ string, _ proxmox.VMPowerParams) error {
	b.sent.Add(1)
	return nil
}
