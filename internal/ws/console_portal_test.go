package ws

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	gorillaws "github.com/gorilla/websocket"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/redis/go-redis/v9"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/auth"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/portal"
	"github.com/bigjakk/nexara/internal/portal/portaltest"
)

// auditSignal is an audit.Publisher that reports each published action.
type auditSignal chan string

func (c auditSignal) ClusterEvent(_ context.Context, _, _, _, _, action string) { c <- action }

// portalFake is portalAccess over canned machines; change mutates them while a
// console's watcher reads.
type portalFake struct {
	mu  sync.Mutex
	dir *portaltest.Directory
	// afterLoad, when set, runs after each Load with the count so far.
	afterLoad func(n int)
	loads     int
}

func (p *portalFake) Enabled(ctx context.Context) (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.dir.Enabled(ctx)
}

func (p *portalFake) Load(ctx context.Context, userID, machineID uuid.UUID) (portal.Access, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	a, err := p.dir.Load(ctx, userID, machineID)
	p.loads++
	if p.afterLoad != nil {
		p.afterLoad(p.loads)
	}
	return a, err
}

func (p *portalFake) NodeName(context.Context, uuid.UUID) (string, error) { return "pve-01", nil }

func (p *portalFake) change(f func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	f()
}

// Every way a portal console's access ends, as a change to the canned machine.
var portalRemovals = map[string]func(d *portaltest.Directory, m *portaltest.Machine){
	"the portal is switched off": func(d *portaltest.Directory, _ *portaltest.Machine) { d.On = false },
	"the machine is suspended": func(_ *portaltest.Directory, m *portaltest.Machine) {
		m.Row.SuspendedAt = pgtype.Timestamptz{Time: portaltest.T0, Valid: true}
	},
	"control.console is withdrawn":         func(_ *portaltest.Directory, m *portaltest.Machine) { m.Row.IsOwner = false },
	"the guest is unavailable":             func(_ *portaltest.Directory, m *portaltest.Machine) { m.VM = nil },
	"the record is detached (a new guest)": func(_ *portaltest.Directory, m *portaltest.Machine) { m.VM.Type = "lxc" },
	"the person is removed":                func(d *portaltest.Directory, m *portaltest.Machine) { delete(d.Machines, m.Row.ID) },
}

// TestPortalConsole: a portal token opens the machine it names, resolved at open
// through portal.Load and Guest, and is closed with 3003 within a tick of any change
// that ends the access, whether the change came before it opened or while it was open.
func TestPortalConsole(t *testing.T) {
	t.Parallel()
	newRedis := func(t *testing.T) *redis.Client {
		t.Helper()
		rdb := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
		t.Cleanup(func() { _ = rdb.Close() })
		return rdb
	}
	openWith := func(t *testing.T, rdb *redis.Client, pve *fakeProxmox, f *portalFake, id uuid.UUID, more ...func(*VNCHandler)) (*gorillaws.Conn, *sessionDB) {
		t.Helper()
		scope := auth.ConsoleScope{PortalMachineID: id.String(), Type: "vm_vnc"}
		sdb := newSessionDB(t, scope, pve.srv.URL)
		sdb.cluster.ID = portaltest.ClusterID
		return openSessionWith(t, "vnc", scope, sdb, 10*time.Millisecond, "", testLogger(),
			append([]func(*VNCHandler){func(h *VNCHandler) { h.portal, h.rdb = f, rdb }}, more...)...), sdb
	}
	open := func(t *testing.T, pve *fakeProxmox, f *portalFake, id uuid.UUID) *gorillaws.Conn {
		t.Helper()
		c, _ := openWith(t, newRedis(t), pve, f, id)
		return c
	}
	newMachine := func() (*portalFake, uuid.UUID, *portaltest.Machine) {
		d := &portaltest.Directory{On: true}
		id, m := d.Add()
		return &portalFake{dir: d}, id, m
	}
	hold := func(t *testing.T) *fakeProxmox {
		t.Helper()
		release := make(chan struct{})
		t.Cleanup(func() { close(release) })
		return newFakeProxmox(t, func(*gorillaws.Conn) { <-release })
	}

	t.Run("opens the guest the record names, on the node and VMID it resolved", func(t *testing.T) {
		t.Parallel()
		f, id, _ := newMachine()
		pve := hold(t)
		readConnected(t, open(t, pve, f, id))
		want := []string{
			"POST /api2/json/nodes/pve-01/qemu/987654321/vncproxy",
			"GET /api2/json/nodes/pve-01/qemu/987654321/vncwebsocket",
		}
		if got := pve.requests(); !slices.Equal(got, want) {
			t.Errorf("Proxmox was sent %q, want %q", got, want)
		}
	})

	t.Run("ServerInit reaches the browser without the desktop name", func(t *testing.T) {
		t.Parallel()
		f, id, _ := newMachine()
		// QEMU: RFB 3.8, VNC authentication, then a name that carries the VMID.
		sends := [][]byte{[]byte("RFB 003.008\n"), {1, 2}, make([]byte, 16), {0, 0, 0, 0}, rfbServerInit("QEMU (vm987654321)")}
		pve := newFakeProxmox(t, func(c *gorillaws.Conn) {
			for i, send := range sends {
				if i > 0 {
					if _, _, err := c.ReadMessage(); err != nil { // the browser's answer to the last
						return
					}
				}
				_ = c.WriteMessage(gorillaws.BinaryMessage, send)
			}
			_, _, _ = c.ReadMessage()
		})
		browser := open(t, pve, f, id)
		readConnected(t, browser)
		var got []byte
		for _, answer := range []string{"RFB 003.008\n", "\x02", string(make([]byte, 16)), "\x01"} {
			_, msg, err := browser.ReadMessage()
			if err != nil {
				t.Fatalf("reading the handshake: %v", err)
			}
			got = append(got, msg...)
			_ = browser.WriteMessage(gorillaws.BinaryMessage, []byte(answer))
		}
		_, msg, _ := browser.ReadMessage()
		if want := append(slices.Concat(sends[:4]...), rfbServerInit("")...); string(append(got, msg...)) != string(want) {
			t.Errorf("the browser was sent %q, want %q", append(got, msg...), want)
		}
	})

	for name, remove := range portalRemovals {
		t.Run("refused at open when "+name, func(t *testing.T) {
			t.Parallel()
			f, id, m := newMachine()
			remove(f.dir, m)
			pve := hold(t)
			browser, sdb := openWith(t, newRedis(t), pve, f, id)
			_ = browser.SetReadDeadline(time.Now().Add(5 * time.Second))
			var err error
			for err == nil {
				_, _, err = browser.ReadMessage()
			}
			if !gorillaws.IsCloseError(err, closeAccessRemoved) {
				t.Fatalf("closed with %v, want %d", err, closeAccessRemoved)
			}
			if got := pve.requests(); len(got) != 0 {
				t.Errorf("Proxmox was sent %q before the access was settled", got)
			}
			if got := sdb.audited(); !hasRefusalRow(got, id) {
				t.Errorf("audit rows = %q, want a console_open_refused row for the machine, via portal", got)
			}
		})
		t.Run("closed within a tick when "+name+" while open", func(t *testing.T) {
			t.Parallel()
			f, id, m := newMachine()
			audited := make(auditSignal, 16)
			browser, sdb := openWith(t, newRedis(t), hold(t), f, id, func(h *VNCHandler) { h.auditPub = audited })
			readConnected(t, browser)
			// The open is audited, with via and the machine, before it is announced.
			if got := sdb.audited(); len(got) != 1 || !strings.Contains(got[0], "portal_console_opened") || !strings.Contains(got[0], `"via":"portal"`) {
				t.Errorf("audit rows after open = %q, want one portal_console_opened via portal", got)
			}
			f.change(func() { remove(f.dir, m) })
			_ = browser.SetReadDeadline(time.Now().Add(5 * time.Second))
			var err error
			for err == nil {
				_, _, err = browser.ReadMessage()
			}
			if !gorillaws.IsCloseError(err, closeAccessRemoved) {
				t.Fatalf("closed with %v, want %d", err, closeAccessRemoved)
			}
			// The close is audited on a context of its own, after the socket: wait for its event.
			for action := range audited {
				if action == "portal_console_access_removed" {
					return
				}
			}
		})
	}

	t.Run("a vanished slot entry closes 1011 and audits portal_console_slot_lost", func(t *testing.T) {
		t.Parallel()
		f, id, _ := newMachine()
		mr := miniredis.RunT(t)
		rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
		t.Cleanup(func() { _ = rdb.Close() })
		audited := make(auditSignal, 16)
		browser, _ := openWith(t, rdb, hold(t), f, id, func(h *VNCHandler) { h.auditPub = audited })
		readConnected(t, browser)
		mr.FlushAll() // a Redis restart: the access still stands, the entry is gone
		_ = browser.SetReadDeadline(time.Now().Add(5 * time.Second))
		var err error
		for err == nil {
			_, _, err = browser.ReadMessage()
		}
		if !gorillaws.IsCloseError(err, gorillaws.CloseInternalServerErr) {
			t.Fatalf("closed with %v, want %d", err, gorillaws.CloseInternalServerErr)
		}
		timeout := time.After(5 * time.Second)
		for {
			select {
			case action := <-audited:
				if action == "portal_console_slot_lost" {
					return
				}
				if action == "portal_console_access_removed" {
					t.Fatal("a lost slot was audited as removed access")
				}
			case <-timeout:
				t.Fatal("no portal_console_slot_lost audit")
			}
		}
	})

	// The password goes to the browser only after one more look at the access.
	t.Run("access withdrawn while Proxmox sets it up never gets the password", func(t *testing.T) {
		t.Parallel()
		f, id, m := newMachine()
		f.afterLoad = func(n int) {
			if n == 1 { // the open's own load; the next is the check before "connected"
				m.Row.IsOwner = false
			}
		}
		browser, sdb := openWith(t, newRedis(t), hold(t), f, id)
		_ = browser.SetReadDeadline(time.Now().Add(5 * time.Second))
		for {
			_, msg, err := browser.ReadMessage()
			if err != nil {
				if !gorillaws.IsCloseError(err, closeAccessRemoved) {
					t.Fatalf("closed with %v, want %d", err, closeAccessRemoved)
				}
				if got := sdb.audited(); !hasRefusalRow(got, id) {
					t.Errorf("audit rows = %q, want a console_open_refused row", got)
				}
				return
			}
			if strings.Contains(string(msg), "connected") || strings.Contains(string(msg), "password") {
				t.Fatalf("the browser was sent %s after its access was withdrawn", msg)
			}
		}
	})

	t.Run("at most two consoles a machine and four a person", func(t *testing.T) {
		t.Parallel()
		d := &portaltest.Directory{On: true}
		ids := make([]uuid.UUID, 0, 3)
		for range 3 {
			id, _ := d.Add()
			ids = append(ids, id)
		}
		f, rdb, pve := &portalFake{dir: d}, newRedis(t), hold(t)
		opens := func(id uuid.UUID) bool {
			c, _ := openWith(t, rdb, pve, f, id)
			_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
			_, msg, err := c.ReadMessage()
			if err == nil && strings.Contains(string(msg), "connected") {
				return true
			}
			if !strings.Contains(string(msg), `"code":"too_many_consoles"`) {
				t.Errorf("a refused console was sent %s, want the too_many_consoles code", msg)
			}
			return false
		}
		for i, tc := range []struct {
			id   uuid.UUID
			want bool
		}{{ids[0], true}, {ids[0], true}, {ids[0], false}, {ids[1], true}, {ids[1], true}, {ids[2], false}} {
			if got := opens(tc.id); got != tc.want {
				t.Fatalf("open %d: connected = %v, want %v", i+1, got, tc.want)
			}
		}
	})

	t.Run("a failed lookup at open is a retryable failure, not a removal", func(t *testing.T) {
		t.Parallel()
		f, id, m := newMachine()
		m.Err = errors.New("db down")
		browser := open(t, hold(t), f, id)
		_ = browser.SetReadDeadline(time.Now().Add(5 * time.Second))
		var err error
		for err == nil {
			_, _, err = browser.ReadMessage()
		}
		if !gorillaws.IsCloseError(err, gorillaws.CloseInternalServerErr) {
			t.Fatalf("closed with %v, want %d", err, gorillaws.CloseInternalServerErr)
		}
	})
}

// TestPortalConsoleAllowed: the watcher's check answers no only for a removal; a
// lookup that fails is an error, which watchCredential counts as a failed check.
func TestPortalConsoleAllowed(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		change  func(d *portaltest.Directory, m *portaltest.Machine)
		want    bool
		wantErr bool
	}{
		"held":                    {func(*portaltest.Directory, *portaltest.Machine) {}, true, false},
		"the machine query fails": {func(_ *portaltest.Directory, m *portaltest.Machine) { m.Err = errors.New("db down") }, false, true},
		"the portal switch fails": {func(d *portaltest.Directory, _ *portaltest.Machine) { d.EnabledErr = errors.New("db down") }, false, true},
		"another console type":    {nil, false, false},
		"no portal access at all": {func(d *portaltest.Directory, _ *portaltest.Machine) { d.Machines = nil }, false, false},
		"the record moved since the dial": {func(_ *portaltest.Directory, m *portaltest.Machine) {
			m.Row.Vmid, m.VM.Vmid = m.Row.Vmid+1, m.VM.Vmid+1
		}, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d := &portaltest.Directory{On: true}
			id, m := d.Add()
			scopeType := "vm_vnc"
			if tt.change == nil { // the guest is a VM and the token says container
				scopeType = "ct_vnc"
			}
			dialled := *m.VM // where the session went
			if tt.change != nil {
				tt.change(d, m)
			}
			got, err := portalConsoleAllowed(&portalFake{dir: d}, uuid.New(), id, scopeType, dialled.ClusterID, dialled.Vmid)(context.Background())
			if got != tt.want || (err != nil) != tt.wantErr {
				t.Errorf("= %v, %v; want %v, error %v", got, err, tt.want, tt.wantErr)
			}
		})
	}
}

// TestPortalTokenClaim: a portal token is claimed once, and a claim that cannot be made
// refuses it; the gate's reuse row is in TestAuthMiddleware_ConsolePathScopeEnforcement.
func TestPortalTokenClaim(t *testing.T) {
	t.Parallel()
	claims := &auth.Claims{}
	claims.ID, claims.ExpiresAt = "jti-1", jwt.NewNumericDate(time.Now().Add(time.Minute))
	rdb := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	s := &Server{redis: rdb}
	if err := s.claimPortalToken(context.Background(), claims); err != nil {
		t.Fatalf("first claim: %v", err)
	}
	if err := s.claimPortalToken(context.Background(), claims); !errors.Is(err, errPortalTokenUsed) {
		t.Errorf("second claim = %v, want errPortalTokenUsed", err)
	}
	if err := (&Server{}).claimPortalToken(context.Background(), claims); err == nil || errors.Is(err, errPortalTokenUsed) {
		t.Errorf("claim with no Redis = %v, want a failure to check", err)
	}
}

// TestPortalGateRefusalsAreAudited: a portal token refused at the real gate, for another
// machine or as a second use, is filed with its machine and via "portal", and each machine
// and reason is filed once.
func TestPortalGateRefusalsAreAudited(t *testing.T) {
	t.Parallel()
	logger := testLogger()
	jwtSvc := auth.NewJWTService("test-secret-key-for-testing-only", 15*time.Minute, 168*time.Hour)
	lookups := &gateLookupDB{}
	queries := db.New(lookups)
	rdb := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	hub := NewHub(logger, 0)
	hub.Run()
	t.Cleanup(hub.Stop)
	server := newTestServer(t, hub, jwtSvc, logger, ServerConfig{
		VNCHandler: NewVNCHandler(queries, "unused", jwtSvc, logger), Queries: queries, Redis: rdb,
	})
	app := fiber.New()
	server.RegisterRoutes(app)
	port := startGateApp(t, app)

	machine := uuid.NewString()
	mint := func() string {
		tok, _, err := jwtSvc.GenerateConsoleToken(uuid.New(), "alice@example.com", "user",
			auth.ConsoleCredential{SessionID: uuid.New()}, auth.ConsoleScope{PortalMachineID: machine, Type: "vm_vnc"}, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	wrong := "/ws/vnc?portal_machine_id=" + uuid.NewString()
	own := "/ws/vnc?portal_machine_id=" + machine
	used := mint()
	for _, step := range []struct {
		path, token string
		status      int
	}{
		{wrong, mint(), 403}, // another machine
		{own, used, 101},
		{own, used, 403}, // the same token again
	} {
		if status, _ := dialGate(t, port, step.path, step.token); status != step.status {
			t.Fatalf("%s: status %d, want %d", step.path, status, step.status)
		}
	}
	var rows []string
	for _, r := range lookups.audited() {
		// The admitted dial reaches the handler, which refuses it for want of a machine: not the gate's.
		if strings.Contains(r, "console_open_refused") && !strings.Contains(r, `"reason":"access"`) {
			rows = append(rows, r)
		}
	}
	if len(rows) != 2 {
		t.Fatalf("refusal rows = %q, want one for each reason", rows)
	}
	for i, reason := range []string{"scope", "replay"} {
		if !strings.Contains(rows[i], `"reason":"`+reason+`"`) || !strings.Contains(rows[i], `"via":"portal"`) ||
			!strings.Contains(rows[i], `"portal_machine_id":"`+machine+`"`) {
			t.Errorf("row %d = %s, want reason %s, via portal and the machine", i, rows[i], reason)
		}
	}
}

// hasRefusalRow reports whether rows hold the handler's console_open_refused row for the machine.
func hasRefusalRow(rows []string, machine uuid.UUID) bool {
	return slices.ContainsFunc(rows, func(r string) bool {
		return strings.Contains(r, "console_open_refused") && strings.Contains(r, `"via":"portal"`) &&
			strings.Contains(r, `"portal_machine_id":"`+machine.String()+`"`)
	})
}

// TestPortalSlots: entries count until released or until their score passes (a console
// whose process died frees itself), over the person's machine, the person and the
// machine; a person's opens of a machine are capped a minute, never another's, under a
// cap of the machine's; and Redis missing refuses.
func TestPortalSlots(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	newRDB := func(t *testing.T) *redis.Client {
		rdb := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
		t.Cleanup(func() { _ = rdb.Close() })
		return rdb
	}
	user, machine := uuid.New(), uuid.New()

	t.Run("an entry that was never released stops counting once its score passes", func(t *testing.T) {
		t.Parallel()
		rdb := newRDB(t)
		for range 2 {
			for _, k := range []string{
				"portal-console:open:um:" + user.String() + ":" + machine.String(),
				"portal-console:open:user:" + user.String(),
				"portal-console:open:machine:" + machine.String(),
			} {
				rdb.ZAdd(ctx, k, redis.Z{Score: float64(time.Now().Add(-time.Minute).Unix()), Member: uuid.NewString()})
			}
		}
		if _, err := acquirePortalSlots(ctx, rdb, user, machine); err != nil {
			t.Fatalf("with only dead entries: %v", err)
		}
	})
	t.Run("the person's machine, release, and refresh", func(t *testing.T) {
		t.Parallel()
		rdb := newRDB(t)
		held := make([]*portalSlots, 0, 2)
		for range 2 {
			s, err := acquirePortalSlots(ctx, rdb, user, machine)
			if err != nil {
				t.Fatal(err)
			}
			held = append(held, s)
		}
		if _, err := acquirePortalSlots(ctx, rdb, user, machine); !errors.Is(err, errPortalTooMany) {
			t.Fatalf("a third console = %v, want errPortalTooMany", err)
		}
		held[0].release()
		if _, err := acquirePortalSlots(ctx, rdb, user, machine); err != nil {
			t.Fatalf("after a release: %v", err)
		}
		rdb.ZAdd(ctx, held[1].keys[0], redis.Z{Score: 1, Member: held[1].member})
		if err := held[1].refresh(ctx); err != nil {
			t.Fatal(err)
		}
		if sc := rdb.ZScore(ctx, held[1].keys[0], held[1].member).Val(); sc < float64(time.Now().Unix()) {
			t.Errorf("the refreshed score is %v, want it ahead of now", sc)
		}
	})
	t.Run("refreshes keep the sets alive, and an entry that is gone is not put back", func(t *testing.T) {
		t.Parallel()
		mr := miniredis.RunT(t)
		rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
		t.Cleanup(func() { _ = rdb.Close() })
		a, _ := acquirePortalSlots(ctx, rdb, user, machine)
		b, _ := acquirePortalSlots(ctx, rdb, user, machine)
		if a == nil || b == nil {
			t.Fatal("two consoles were refused")
		}
		for range 5 { // far longer than the sets' expiry in all, each step shorter than it
			mr.FastForward(portalSlotKeyTTL - time.Second)
			if err := errors.Join(a.refresh(ctx), b.refresh(ctx)); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := acquirePortalSlots(ctx, rdb, user, machine); !errors.Is(err, errPortalTooMany) {
			t.Fatalf("a third console after the sets outlived their first expiry = %v, want errPortalTooMany", err)
		}
		mr.FastForward(2 * portalSlotKeyTTL) // nothing refreshed: the sets are gone
		if err := a.refresh(ctx); !errors.Is(err, errPortalEntryGone) {
			t.Fatalf("refresh of a vanished entry = %v, want errPortalEntryGone", err)
		}
		if n := rdb.Exists(ctx, a.keys...).Val(); n != 0 {
			t.Errorf("%d sets were re-created by the refresh", n)
		}
	})
	t.Run("a machine holds four consoles across its people", func(t *testing.T) {
		t.Parallel()
		rdb := newRDB(t)
		for i := range 4 {
			if _, err := acquirePortalSlots(ctx, rdb, uuid.New(), machine); err != nil {
				t.Fatalf("console %d: %v", i+1, err)
			}
		}
		if _, err := acquirePortalSlots(ctx, rdb, uuid.New(), machine); !errors.Is(err, errPortalTooMany) {
			t.Errorf("a fifth person's console = %v, want errPortalTooMany", err)
		}
	})
	t.Run("a person's opens of a machine are capped a minute, under the machine's cap", func(t *testing.T) {
		t.Parallel()
		// The minute's counters seeded: A at their cap, the machine one short of its own. A
		// minute that turns mid-test reads other counters, so that run is tried again.
		for attempt := 0; ; attempt++ {
			rdb := newRDB(t)
			minute := strconv.FormatInt(time.Now().Unix()/60, 10)
			a := uuid.New()
			rdb.Set(ctx, "portal-console:opens:um:"+a.String()+":"+machine.String()+":"+minute, portalOpensPerMinute, 0)
			rdb.Set(ctx, "portal-console:opens:machine:"+machine.String()+":"+minute, portalMachineOpensPerMinute-1, 0)
			errs := make([]error, 0, 3)
			for _, person := range []uuid.UUID{a, uuid.New(), uuid.New()} {
				_, err := acquirePortalSlots(ctx, rdb, person, machine)
				errs = append(errs, err)
			}
			if attempt == 0 && strconv.FormatInt(time.Now().Unix()/60, 10) != minute {
				continue
			}
			if !errors.Is(errs[0], errPortalTooMany) || errs[1] != nil || !errors.Is(errs[2], errPortalTooMany) {
				t.Errorf("A past their cap, B, then C past the machine's = %v; want refused, admitted, refused", errs)
			}
			return
		}
	})
	t.Run("no Redis refuses, as a failure", func(t *testing.T) {
		t.Parallel()
		if _, err := acquirePortalSlots(ctx, nil, user, machine); err == nil || errors.Is(err, errPortalTooMany) {
			t.Errorf("no Redis = %v, want a failure to count", err)
		}
	})
}
