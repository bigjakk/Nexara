package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/portal"
	"github.com/bigjakk/nexara/internal/portal/portaltest"
	"github.com/bigjakk/nexara/internal/proxmox"
)

type fakePasswordBackend struct {
	method     string
	methodErr  error
	setErr     error
	resets     int64
	reserveErr error
	log        []string // the order of what happened: "reserve", "set:<user>"
	audits     []string // action + " " + details
}

func (f *fakePasswordBackend) Method(fiber.Ctx, db.Vm) (string, error) { return f.method, f.methodErr }

func (f *fakePasswordBackend) SetViaAgent(_ fiber.Ctx, _ db.Vm, user, _ string) error {
	f.log = append(f.log, "set:"+user)
	return f.setErr
}

func (f *fakePasswordBackend) Reserve(_ fiber.Ctx, _ db.Vm, _ uuid.UUID, _ time.Time, limit int64) (bool, error) {
	if f.reserveErr != nil {
		return false, f.reserveErr
	}
	if f.resets >= limit {
		return false, nil
	}
	f.log = append(f.log, "reserve")
	return true, nil
}

func (f *fakePasswordBackend) Audit(_ fiber.Ctx, _ db.Vm, _ uuid.UUID, action string, details json.RawMessage) {
	f.audits = append(f.audits, action+" "+string(details))
}

func portalPasswordApp(t *testing.T, f *portaltest.Directory, b PortalPasswordBackend) *fiber.App {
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
		"username":   {Type: apischema.String, Optional: true},
		"password":   {Type: apischema.String, Optional: true},
	}
	h := &PortalPasswordHandler{backend: b}
	path := "/portal/machines/:machine_id/password"
	app.Get(path, RequirePortalPermission(portal.SettingsPassword), withRequestParams(t, props, []string{"machine_id"}, h.Method))
	app.Post(path, RequirePortalPermission(portal.SettingsPassword), withRequestParams(t, props, []string{"machine_id"}, h.Reset))
	return app
}

// GET and POST: the container and permission refusals, the validation (before anything is
// sent), each method's answer and the one 409 when nothing can reset it, and the limit.
func TestPortalPasswordRoutes(t *testing.T) {
	t.Parallel()
	good := `{"username": "root", "password": "correct-horse"}`
	tests := []struct {
		name   string
		get    bool
		body   string
		setup  func(m *portaltest.Machine)
		back   fakePasswordBackend
		status int
		slug   string
		want   []string
	}{
		{"method is read", true, "", nil, fakePasswordBackend{method: "none"}, 200, "", nil},
		{"agent", false, good, nil, fakePasswordBackend{method: "agent"}, 200, "", []string{"reserve", "set:root"}},
		{"a ping that failed is not no agent", false, good, nil, fakePasswordBackend{methodErr: errors.New("timeout")}, 503, "unavailable", nil},
		{"a ping that failed on the method read", true, "", nil, fakePasswordBackend{methodErr: errors.New("500")}, 503, "unavailable", nil},
		{"a restore is open", false, good, func(m *portaltest.Machine) { m.Restore = openRestoreRow() }, fakePasswordBackend{method: "agent"}, 409, "restore_running", nil},
		{"nothing to use", false, good, nil, fakePasswordBackend{method: "none"}, 409, "agent_unavailable", nil},
		{"a stopped machine", false, good, func(m *portaltest.Machine) { m.VM.Status = "stopped" }, fakePasswordBackend{method: "none"}, 409, "not_running", nil},
		{"a container", false, good, func(m *portaltest.Machine) { m.VM.Type = "lxc"; m.Row.GuestType = "lxc" }, fakePasswordBackend{method: "agent"}, 409, "not_supported", nil},
		{"a container's method", true, "", func(m *portaltest.Machine) { m.VM.Type = "lxc"; m.Row.GuestType = "lxc" }, fakePasswordBackend{}, 409, "not_supported", nil},
		{"without the permission", false, good, func(m *portaltest.Machine) {
			m.Row.IsOwner, m.Row.MemberPermissions = false, []string{string(portal.MachineRead)}
		}, fakePasswordBackend{method: "agent"}, 403, "", nil},
		{"a name that starts with a dash", false, `{"username": "-root", "password": "correct-horse"}`, nil, fakePasswordBackend{method: "agent"}, 422, "invalid_username", nil},
		{"a name with a space", false, `{"username": "a b", "password": "correct-horse"}`, nil, fakePasswordBackend{method: "agent"}, 422, "invalid_username", nil},
		{"a name of 33", false, `{"username": "` + strings.Repeat("a", 33) + `", "password": "correct-horse"}`, nil, fakePasswordBackend{method: "agent"}, 422, "invalid_username", nil},
		{"a name of 32", false, `{"username": "` + strings.Repeat("a", 32) + `", "password": "correct-horse"}`, nil, fakePasswordBackend{method: "agent"}, 200, "", []string{"reserve", "set:" + strings.Repeat("a", 32)}},
		{"a short password", false, `{"username": "root", "password": "abcd"}`, nil, fakePasswordBackend{method: "agent"}, 422, "invalid_password", nil},
		{"a control character", false, `{"username": "root", "password": "abc\ndef"}`, nil, fakePasswordBackend{method: "agent"}, 422, "invalid_password", nil},
		{"a line separator in the password", false, `{"username": "root", "password": "abc\u2028def"}`, nil, fakePasswordBackend{method: "agent"}, 422, "invalid_password", nil},
		{"a line separator in the name", false, `{"username": "ro\u2028ot", "password": "correct-horse"}`, nil, fakePasswordBackend{method: "agent"}, 422, "invalid_username", nil},
		{"a password of 1025", false, `{"username": "root", "password": "` + strings.Repeat("a", 1025) + `"}`, nil, fakePasswordBackend{method: "agent"}, 422, "invalid_password", nil},
		{"the sixth reset in an hour", false, good, nil, fakePasswordBackend{method: "agent", resets: 5}, 429, "too_many_resets", nil},
		{"Proxmox refuses", false, good, nil, fakePasswordBackend{method: "agent", setErr: errors.New("500 on pve-01 192.0.2.5")}, 502, "password_failed", []string{"reserve", "set:root"}},
		{"the guest refuses", false, good, nil, fakePasswordBackend{method: "agent", setErr: &proxmox.APIError{StatusCode: 500,
			Message: "Agent error: failed to set password: The user name could not be found."}}, 422, "password_refused", []string{"reserve", "set:root"}},
		{"the agent refuses inside a 200", false, good, nil, fakePasswordBackend{method: "agent", setErr: &proxmox.AgentRefusedError{
			Command: "set-user-password", Desc: "denied"}}, 422, "password_refused", []string{"reserve", "set:root"}},
		{"the reservation cannot be filed", false, good, nil, fakePasswordBackend{method: "agent", reserveErr: errors.New("db down")}, 503, "", nil},
		{"the method cannot be read", false, good, nil, fakePasswordBackend{methodErr: errors.New("db down")}, 503, "unavailable", nil},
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
			app := portalPasswordApp(t, f, &b)
			target := "/portal/machines/" + id.String() + "/password"
			var status int
			var raw string
			if tc.get {
				status, _, raw = portalGet(t, app, target)
			} else {
				status, raw = portalPost(t, app, target, tc.body)
			}
			if status != tc.status || tc.slug != "" && !strings.Contains(raw, `"slug":"`+tc.slug+`"`) {
				t.Fatalf("status %d (%s), want %d %s", status, raw, tc.status, tc.slug)
			}
			if strings.Join(b.log, ",") != strings.Join(tc.want, ",") {
				t.Errorf("did %v, want %v", b.log, tc.want)
			}
			for _, leak := range []string{"pve-01", "192.0.2.5", "987654321", "correct-horse", "could not be found"} {
				if strings.Contains(raw, leak) {
					t.Errorf("body %s carries %q", raw, leak)
				}
			}
		})
	}
}

// The method's answer names the machine's OS family, which the form's default user follows,
// and, when no reset is possible, why.
func TestPortalPasswordMethodAnswer(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ status, ostype, method, os, reason string }{
		{"running", "mswindows", "agent", "windows", ""},
		{"stopped", "l26", "none", "linux", "not_running"},
		{"running", "", "none", "other", "no_agent"},
	} {
		f := &portaltest.Directory{On: true}
		id, m := f.Add()
		m.VM.Status, m.VM.Ostype = tc.status, tc.ostype
		app := portalPasswordApp(t, f, &fakePasswordBackend{method: tc.method})
		status, _, raw := portalGet(t, app, "/portal/machines/"+id.String()+"/password")
		wantReason := tc.reason == "" && !strings.Contains(raw, `"reason"`) || tc.reason != "" && strings.Contains(raw, `"reason":"`+tc.reason+`"`)
		if status != 200 || !strings.Contains(raw, `"os":"`+tc.os+`"`) || !wantReason {
			t.Errorf("%s %q: %d %s, want os %s and reason %q", tc.status, tc.ostype, status, raw, tc.os, tc.reason)
		}
	}
}

// The OS family comes from the agent's report when there is one, else the Proxmox ostype.
func TestPortalGuestOS(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ ostype, config, want string }{
		{"mswindows", "win11", "windows"},
		{"", "w2k8", "windows"},
		{"l26", "l26", "linux"},
		{"ubuntu", "", "linux"},
		{"ubuntu", "win11", "linux"}, // the running OS wins over a wrong setting
		{"freebsd", "other", "other"},
		{"", "", "other"},
	} {
		if got := portalGuestOS(db.Vm{Ostype: tc.ostype, ConfigOstype: tc.config}); got != tc.want {
			t.Errorf("ostype %q, config %q: %s, want %s", tc.ostype, tc.config, got, tc.want)
		}
	}
}

// The password reaches the backend call and nothing else: not the audit row (its details
// name the user and the method), not the log, not the answer, even when the failure the
// backend reports repeats it. The logger is process-wide, so this test is not parallel.
func TestPortalPasswordNeverLeaks(t *testing.T) {
	const secret = "Zq9-sentinel-secret-7"
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	for _, fail := range []error{nil, errors.New("the agent said " + secret + " is wrong")} {
		f := &portaltest.Directory{On: true}
		id, _ := f.Add()
		b := &fakePasswordBackend{method: "agent", setErr: fail}
		status, raw := portalPost(t, portalPasswordApp(t, f, b), "/portal/machines/"+id.String()+"/password",
			`{"username": "alice", "password": "`+secret+`"}`)
		if status != 200 && status != 502 {
			t.Fatalf("status %d (%s)", status, raw)
		}
		all := raw + strings.Join(b.audits, "\n") + logs.String()
		if strings.Contains(all, secret) {
			t.Errorf("the password reached the answer, an audit row or the log (fail=%v):\n%s", fail, all)
		}
		if len(b.audits) != 1 || !strings.Contains(b.audits[0], `"username":"alice"`) || !strings.Contains(b.audits[0], `"method":"agent"`) {
			t.Errorf("audit = %v, want one row naming the user and the method", b.audits)
		}
	}
}

type fakeResetStore struct {
	mu              sync.Mutex
	begins, commits int
	rollbacks       int
	count           int64
	insertErr       error
	calls           []string
}

type fakeResetTx struct{ s *fakeResetStore }

func (s *fakeResetStore) Begin(context.Context) (portalResetTx, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.begins++
	return fakeResetTx{s}, nil
}

func (t fakeResetTx) note(c string) {
	t.s.mu.Lock()
	defer t.s.mu.Unlock()
	t.s.calls = append(t.s.calls, c)
}
func (t fakeResetTx) Lock(context.Context, uuid.UUID) error { t.note("lock"); return nil }
func (t fakeResetTx) Count(context.Context, uuid.UUID, time.Time) (int64, error) {
	t.note("count")
	return t.s.count, nil
}
func (t fakeResetTx) Insert(context.Context, db.InsertAuditLogParams) (func(), error) {
	t.note("insert")
	return func() { t.note("announce") }, t.s.insertErr
}
func (t fakeResetTx) Commit(context.Context) error {
	t.note("commit")
	t.s.mu.Lock()
	defer t.s.mu.Unlock()
	t.s.commits++
	return nil
}

func (t fakeResetTx) Rollback(context.Context) error {
	t.s.mu.Lock()
	defer t.s.mu.Unlock()
	t.s.rollbacks++
	return nil
}

// A reservation is one transaction and nothing else: lock, count, insert, commit, then announce,
// with no second connection asked of the pool (Begin is the store's only door, taken once per call,
// so concurrent calls cannot park one connection while waiting for another). A full count or a
// failed insert files and commits nothing.
func TestReservePortalReset(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		store   *fakeResetStore
		want    bool
		wantErr bool
		calls   string
	}{
		{"under the limit", &fakeResetStore{count: 4}, true, false, "lock count insert commit announce"},
		{"at the limit", &fakeResetStore{count: 5}, false, false, "lock count"},
		{"the attempt cannot be filed", &fakeResetStore{insertErr: errors.New("db down")}, false, true, "lock count insert"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			st := tc.store
			ok, err := reservePortalReset(context.Background(), st, uuid.New(), time.Now(), 5, db.InsertAuditLogParams{})
			if ok != tc.want || (err != nil) != tc.wantErr || strings.Join(st.calls, " ") != tc.calls || st.begins != 1 || st.commits+st.rollbacks < 1 {
				t.Errorf("= %v, %v; calls %q, begins %d", ok, err, strings.Join(st.calls, " "), st.begins)
			}
			if !tc.want && st.commits != 0 {
				t.Errorf("committed a refused reservation")
			}
		})
	}
	var st fakeResetStore
	var wg sync.WaitGroup
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = reservePortalReset(context.Background(), &st, uuid.New(), time.Now(), 5, db.InsertAuditLogParams{})
		}()
	}
	wg.Wait()
	if st.begins != 12 {
		t.Errorf("12 reservations asked the pool %d times, want once each", st.begins)
	}
}

type fakePinger struct {
	res   json.RawMessage
	err   error
	calls int
}

func (f *fakePinger) GuestAgentRead(context.Context, string, int, string) (json.RawMessage, error) {
	f.calls++
	return f.res, f.err
}

// The method decision itself (the real backend's Method runs it): a ping that fails any way but
// "no agent" is an error, never none.
func TestPortalPasswordMethod(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		status  string
		ping    fakePinger
		want    string
		wantErr bool
		pinged  int
	}{
		{"the agent answers", "running", fakePinger{res: json.RawMessage("{}")}, "agent", false, 1},
		{"no agent answers", "running", fakePinger{}, "none", false, 1},
		{"the ping times out", "running", fakePinger{err: context.DeadlineExceeded}, "", true, 1},
		{"the node fails", "running", fakePinger{err: errors.New("500 Internal Server Error")}, "", true, 1},
		{"not running is not pinged", "stopped", fakePinger{err: errors.New("never asked")}, "none", false, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ping := tc.ping
			got, err := portalPasswordMethod(context.Background(), &ping, "pve-01", db.Vm{Status: tc.status, Vmid: 100})
			if got != tc.want || (err != nil) != tc.wantErr || ping.calls != tc.pinged {
				t.Errorf("= %q, %v after %d pings, want %q (err %v) after %d", got, err, ping.calls, tc.want, tc.wantErr, tc.pinged)
			}
		})
	}
}
