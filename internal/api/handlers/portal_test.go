package handlers

import (
	"encoding/json"
	"errors"
	"io"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/portal"
	"github.com/bigjakk/nexara/internal/portal/portaltest"
)

// portalErrorHandler renders what api.errorHandler does for the fields these tests read.
func portalErrorHandler(c fiber.Ctx, err error) error {
	code, message, slug := fiber.StatusInternalServerError, "Internal Server Error", ""
	var fe *fiber.Error
	if errors.As(err, &fe) {
		code, message = fe.Code, fe.Message
	}
	var named interface{ ErrorSlug() string }
	if errors.As(err, &named) {
		slug = named.ErrorSlug()
	}
	return c.Status(code).JSON(fiber.Map{"slug": slug, "message": message})
}

// portalApp mounts the three portal routes the way the registry does: the loader and,
// when staff is true, an RBAC engine granting something, in Locals.
func portalApp(f *portaltest.Directory, withUser, withLoader, staff bool, gate portal.Permission) *fiber.App {
	return portalAppAs(f, AuthMethodSession, withUser, withLoader, staff, gate)
}

// portalAppAs is portalApp for a request authenticated by method.
func portalAppAs(f *portaltest.Directory, method string, withUser, withLoader, staff bool, gate portal.Permission) *fiber.App {
	app := fiber.New(fiber.Config{ErrorHandler: portalErrorHandler})
	app.Use(func(c fiber.Ctx) error {
		c.Locals(LocalsAuthMethod, method)
		if withUser {
			c.Locals("user_id", uuid.New())
			role := ""
			if staff {
				role = "admin"
			}
			c.Locals("rbac_engine", &stubEngine{role: role})
		}
		if withLoader {
			c.Locals(LocalsPortalLoader, PortalDirectory(f))
		}
		return c.Next()
	})
	h := NewPortalHandler(f)
	app.Get("/portal/me", func(c fiber.Ctx) error { return h.Me(c, nil) })
	app.Get("/portal/machines", func(c fiber.Ctx) error { return h.ListMachines(c, nil) })
	app.Get("/portal/machines/:machine_id", RequirePortalPermission(gate), func(c fiber.Ctx) error { return h.GetMachine(c, nil) })
	return app
}

func portalGet(t *testing.T, app *fiber.App, target string) (int, map[string]any, string) {
	t.Helper()
	resp, err := app.Test(httptest.NewRequest("GET", target, nil))
	if err != nil {
		t.Fatalf("GET %s: %v", target, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	return resp.StatusCode, body, string(raw)
}

const portalNotFoundBody = `{"message":"Machine not found","slug":""}`

// The gate's outcomes in the order it decides them. Every refusal that does not tell a
// member something about their own machine is the one fixed 404 body.
func TestRequirePortalPermissionOutcomes(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		perm       portal.Permission
		noUser     bool
		noLoader   bool
		setup      func(f *portaltest.Directory, m *portaltest.Machine)
		path       string // "" is the machine's id
		want       int
		wantSlug   string
		wantBody   string // the whole body, when it must be exact
		wantAudits int
	}{
		{name: "member passes", perm: portal.MachineRead, want: 200},
		{name: "no session", perm: portal.MachineRead, noUser: true, want: 401},
		{name: "no loader fails closed", perm: portal.MachineRead, noLoader: true, want: 500},
		{name: "portal off", perm: portal.MachineRead, want: 404, wantBody: portalNotFoundBody,
			setup: func(f *portaltest.Directory, _ *portaltest.Machine) { f.On = false }},
		{name: "settings unreadable", perm: portal.MachineRead, want: 503,
			setup: func(f *portaltest.Directory, _ *portaltest.Machine) { f.EnabledErr = errors.New("db down") }},
		{name: "not an id", perm: portal.MachineRead, path: "not-a-uuid", want: 404, wantBody: portalNotFoundBody},
		{name: "a urn id is no id", perm: portal.MachineRead, path: "urn:uuid:", want: 404, wantBody: portalNotFoundBody},
		{name: "unknown machine", perm: portal.MachineRead, path: uuid.NewString(), want: 404, wantBody: portalNotFoundBody},
		{name: "detached by this request", perm: portal.MachineRead, want: 404, wantBody: portalNotFoundBody, wantAudits: 1,
			setup: func(_ *portaltest.Directory, m *portaltest.Machine) { m.VM.Type = "lxc" }},
		{name: "lookup fails", perm: portal.MachineRead, want: 503,
			setup: func(_ *portaltest.Directory, m *portaltest.Machine) { m.Err = errors.New("db down") }},
		{name: "member without the permission", perm: portal.ControlStart, want: 403,
			setup: func(_ *portaltest.Directory, m *portaltest.Machine) { m.Row.IsOwner = false }},
		{name: "suspended", perm: portal.ControlStart, want: 409, wantSlug: "machine_suspended",
			setup: func(_ *portaltest.Directory, m *portaltest.Machine) {
				m.Row.SuspendedAt = pgtype.Timestamptz{Time: portaltest.T0, Valid: true}
			}},
		{name: "unavailable", perm: portal.ControlStart, want: 409, wantSlug: "machine_unavailable",
			setup: func(_ *portaltest.Directory, m *portaltest.Machine) { m.VM = nil }},
		{name: "a read passes on a suspended machine", perm: portal.MachineRead, want: 200,
			setup: func(_ *portaltest.Directory, m *portaltest.Machine) {
				m.Row.SuspendedAt = pgtype.Timestamptz{Time: portaltest.T0, Valid: true}
			}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := &portaltest.Directory{On: true}
			id, m := f.Add()
			if tc.setup != nil {
				tc.setup(f, m)
			}
			app := fiber.New(fiber.Config{ErrorHandler: portalErrorHandler})
			app.Use(func(c fiber.Ctx) error {
				c.Locals(LocalsAuthMethod, AuthMethodSession)
				if !tc.noUser {
					c.Locals("user_id", uuid.New())
				}
				if !tc.noLoader {
					c.Locals(LocalsPortalLoader, PortalDirectory(f))
				}
				return c.Next()
			})
			var held portal.Access
			app.Get("/m/:machine_id", RequirePortalPermission(tc.perm), func(c fiber.Ctx) error {
				held, _ = c.Locals(LocalsPortalAccess).(portal.Access)
				return c.SendStatus(200)
			})
			// The member's own machine, spelled in the urn form, which uuid.Parse accepts and the schema does not.
			target := tc.path
			switch target {
			case "":
				target = id.String()
			case "urn:uuid:":
				target = "urn:uuid:" + id.String()
			}
			status, body, raw := portalGet(t, app, "/m/"+target)
			if status != tc.want {
				t.Fatalf("status = %d (%s), want %d", status, raw, tc.want)
			}
			if tc.wantSlug != "" && body["slug"] != tc.wantSlug {
				t.Errorf("slug = %v, want %s", body["slug"], tc.wantSlug)
			}
			if tc.wantBody != "" && raw != tc.wantBody {
				t.Errorf("body = %s, want %s", raw, tc.wantBody)
			}
			if len(f.Audits) != tc.wantAudits || (tc.wantAudits == 1 && f.Audits[0].MachineID != id) {
				t.Errorf("audits = %v, want %d for the machine", f.Audits, tc.wantAudits)
			}
			if passed := held.MachineID == id; passed != (tc.want == 200) {
				t.Errorf("the handler saw access for the machine: %v, want %v", passed, tc.want == 200)
			}
		})
	}
}

// Both SelfService entry points and the gate refuse a request that is not an interactive
// session, a member's API key included: the first build has no portal API keys.
func TestPortalRefusesAnAPIKey(t *testing.T) {
	t.Parallel()
	f := &portaltest.Directory{On: true}
	id, _ := f.Add()
	app := portalAppAs(f, AuthMethodAPIKey, true, true, false, portal.MachineRead)
	for _, path := range []string{"/portal/me", "/portal/machines", "/portal/machines/" + id.String()} {
		if status, _, raw := portalGet(t, app, path); status != 403 {
			t.Errorf("GET %s with an API key = %d (%s), want 403", path, status, raw)
		}
	}
}

func TestPortalMe(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		on    bool
		staff bool
		count int
		want  string
	}{
		{"off", false, false, 2, `{"enabled":false,"staff":false,"machine_count":0}`},
		{"on, a member", true, false, 2, `{"enabled":true,"staff":false,"machine_count":2}`},
		{"on, staff with none", true, true, 0, `{"enabled":true,"staff":true,"machine_count":0}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := &portaltest.Directory{On: tc.on}
			for range tc.count {
				f.Add()
			}
			_, _, raw := portalGet(t, portalApp(f, true, true, tc.staff, portal.MachineRead), "/portal/me")
			if raw != tc.want {
				t.Errorf("body = %s, want %s", raw, tc.want)
			}
		})
	}
}

func TestPortalListMachines(t *testing.T) {
	t.Parallel()
	f := &portaltest.Directory{On: true}
	okID, _ := f.Add()
	_, other := f.Add()
	other.Row.Vmid, other.VM.Vmid, other.Row.GuestType = portaltest.Vmid+1, portaltest.Vmid+1, "lxc"
	other.VM.Type = "lxc"
	other.Row.SuspendedAt = pgtype.Timestamptz{Time: portaltest.T0, Valid: true}
	_, gone := f.Add()
	gone.Row.Vmid, gone.VM.Vmid, gone.VM.Type = portaltest.Vmid+2, portaltest.Vmid+2, "lxc" // a different guest: detached, so skipped
	_, noVM := f.Add()
	noVM.Row.Vmid, noVM.VM, noVM.Row.DisplayName = portaltest.Vmid+3, nil, "linux04"
	noVM.Row.RestoreAttentionAt = pgtype.Timestamptz{Time: portaltest.T0, Valid: true}
	noVM.Restore = &db.GetPortalRestoreStateRow{State: "failed", Outcome: "failed_gone", CreatedAt: portaltest.T0}

	status, body, raw := portalGet(t, portalApp(f, true, true, false, portal.MachineRead), "/portal/machines")
	if status != 200 {
		t.Fatalf("status = %d (%s)", status, raw)
	}
	items, _ := body["items"].([]any)
	if len(items) != 3 || body["total"] != float64(3) {
		t.Fatalf("items = %d, total = %v, want the three that are not detached: %s", len(items), body["total"], raw)
	}
	first := items[0].(map[string]any)
	if first["id"] != okID.String() || first["name"] != "linux01" || first["kind"] != "vm" || first["state"] != "running" || first["available"] != true {
		t.Errorf("available machine = %v", first)
	}
	if last := items[2].(map[string]any); last["name"] != "linux04" || last["state"] != "unavailable" || last["available"] != false {
		t.Errorf("a machine with no guest = %v, want the stored name and state unavailable", last)
	}
	if lost, _ := items[2].(map[string]any)["gone"].(map[string]any); first["gone"] != nil || lost["outcome"] != "failed_gone" || lost["attention"] != true {
		t.Errorf("gone = %v and %v, want null and the restore that removed the machine", first["gone"], lost)
	}
	if items[1].(map[string]any)["suspended"] != true || first["suspended"] != false {
		t.Errorf("suspended = %v and %v, want true for the held machine and false for the other", items[1].(map[string]any)["suspended"], first["suspended"])
	}
	if kind := items[1].(map[string]any)["kind"]; kind != "container" {
		t.Errorf("lxc kind = %v, want container", kind)
	}
	if len(f.Audits) != 1 {
		t.Errorf("audits = %d, want one for the detached record", len(f.Audits))
	}

	off := &portaltest.Directory{}
	if status, _, raw := portalGet(t, portalApp(off, true, true, false, portal.MachineRead), "/portal/machines"); status != 404 || raw != portalNotFoundBody {
		t.Errorf("portal off: %d %s, want the fixed 404", status, raw)
	}
}

func TestPortalGetMachine(t *testing.T) {
	t.Parallel()
	f := &portaltest.Directory{On: true}
	id, m := f.Add()
	app := portalApp(f, true, true, false, portal.MachineRead)

	_, body, raw := portalGet(t, app, "/portal/machines/"+id.String())
	if body["cpu_count"] != float64(2) || body["memory_bytes"] != float64(2<<30) || body["disk_bytes"] != float64(20<<30) ||
		body["uptime_seconds"] != float64(99) || body["os"] != "l26" ||
		body["snapshot_limit"] != float64(3) || body["memory_snapshots"] != true || body["suspended"] != false {
		t.Errorf("available detail = %s", raw)
	}

	if r, ok := body["restore"]; !ok || r != nil {
		t.Errorf("a machine with no restore shows restore = %v, want null", r)
	}
	// The open restore, else the latest: only the state, the times and the outcome.
	m.Restore = &db.GetPortalRestoreStateRow{State: "running", IsOpen: true, CreatedAt: portaltest.T0, BackupTime: portaltest.T0.Add(-time.Hour)}
	_, body, raw = portalGet(t, app, "/portal/machines/"+id.String())
	if r, _ := body["restore"].(map[string]any); len(r) != 6 || r["state"] != "running" || r["outcome"] != "" ||
		r["started_at"] != portaltest.T0.Format(time.RFC3339) || r["backup_time"] != portaltest.T0.Add(-time.Hour).Format(time.RFC3339) {
		t.Errorf("restore in %s, want its state, times and an empty outcome", raw)
	}
	if r, _ := body["restore"].(map[string]any); r["attention"] != false {
		t.Errorf("an open restore of an unflagged machine: attention = %v", r["attention"])
	}
	// Attention is exactly what makes power, Check and Restore answer needs_provider.
	m.Row.RestoreAttentionAt = pgtype.Timestamptz{Time: portaltest.T0, Valid: true}
	m.Restore = &db.GetPortalRestoreStateRow{State: "failed", Outcome: "failed_empty", FirewallOk: true, CreatedAt: portaltest.T0}
	_, body, _ = portalGet(t, app, "/portal/machines/"+id.String())
	if r, _ := body["restore"].(map[string]any); r["attention"] != false {
		t.Errorf("a retryable failed restore: attention = %v, want false", r["attention"])
	}
	m.Restore.FirewallOk = false
	_, body, _ = portalGet(t, app, "/portal/machines/"+id.String())
	if r, _ := body["restore"].(map[string]any); r["attention"] != true {
		t.Errorf("a flagged machine: attention = %v, want true", r["attention"])
	}
	// The page says staff were told only once a notice of this flag went out (or, the flag cleared, of this restore).
	at := func(d time.Duration) pgtype.Timestamptz {
		return pgtype.Timestamptz{Time: portaltest.T0.Add(d), Valid: true}
	}
	for _, tc := range []struct {
		name       string
		flag, told pgtype.Timestamptz
		want       bool
	}{
		{"not told", at(0), pgtype.Timestamptz{}, false},
		{"told of an earlier flag", at(0), at(-time.Hour), false},
		{"told", at(0), at(0), true},
		{"resolved after being told", pgtype.Timestamptz{}, at(time.Minute), true},
		{"told only of an earlier restore", pgtype.Timestamptz{}, at(-time.Hour), false},
	} {
		m.Row.RestoreAttentionAt, m.Row.RestoreAttentionNotifiedAt = tc.flag, tc.told
		_, body, _ = portalGet(t, app, "/portal/machines/"+id.String())
		if r, _ := body["restore"].(map[string]any); r["provider_told"] != tc.want {
			t.Errorf("%s: provider_told = %v, want %v", tc.name, r["provider_told"], tc.want)
		}
	}
	m.Row.RestoreAttentionNotifiedAt = pgtype.Timestamptz{}
	m.Row.RestoreAttentionAt, m.Restore = pgtype.Timestamptz{}, nil

	if len(f.Opened) != 0 {
		t.Errorf("an owner's read stamped a first open: %v", f.Opened)
	}
	m.Row.IsOwner, m.Row.DisplayName = false, "linux01"
	portalGet(t, app, "/portal/machines/"+id.String())
	if len(f.Opened) != 1 || f.Opened[0] != id {
		t.Errorf("a member's read stamped %v, want the machine once", f.Opened)
	}
	f.OpenedErr = errors.New("db down")
	if status, _, _ := portalGet(t, app, "/portal/machines/"+id.String()); status != 200 {
		t.Errorf("a failed stamp answered %d, want the read to go on", status)
	}

	m.VM = nil
	_, body, _ = portalGet(t, app, "/portal/machines/"+id.String())
	for _, k := range []string{"cpu_count", "memory_bytes", "disk_bytes", "uptime_seconds", "os"} {
		if _, ok := body[k]; ok {
			t.Errorf("an unavailable machine's detail carries %q", k)
		}
	}
	if body["state"] != "unavailable" || body["name"] != "linux01" {
		t.Errorf("unavailable detail = %v", body)
	}
}

// The responses are allowlists: each shape's JSON keys, exactly, and none of the backend
// values the fixtures hold (node, cluster, pool, tags, HA) anywhere in a body.
func TestPortalResponseShapes(t *testing.T) {
	t.Parallel()
	item := []string{"available", "gone", "id", "is_owner", "kind", "name", "permissions", "state", "suspended", "usage"}
	detail := append(slices.Clone(item), "cpu_count", "disk_bytes", "history", "memory_bytes", "memory_snapshots", "os", "restore", "snapshot_limit", "uptime_seconds")
	slices.Sort(detail)
	tests := []struct {
		name, path string
		pick       func(map[string]any) map[string]any
		want       []string
	}{
		{"me", "/portal/me", func(b map[string]any) map[string]any { return b }, []string{"enabled", "machine_count", "staff"}},
		{"list item", "/portal/machines", func(b map[string]any) map[string]any { return b["items"].([]any)[0].(map[string]any) }, item},
		{"detail", "/portal/machines/", func(b map[string]any) map[string]any { return b }, detail},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := &portaltest.Directory{On: true}
			id, m := f.Add()
			m.VM.Name = "VM " + strconv.Itoa(portaltest.Vmid) // Proxmox's default name shows the VMID
			path := tc.path
			if strings.HasSuffix(path, "/") {
				path += id.String()
			}
			_, body, raw := portalGet(t, portalApp(f, true, true, false, portal.MachineRead), path)
			var got []string
			for k := range tc.pick(body) {
				got = append(got, k)
			}
			slices.Sort(got)
			if !slices.Equal(got, tc.want) {
				t.Errorf("keys = %v, want %v", got, tc.want)
			}
			for _, leak := range []string{portaltest.ClusterID.String(), portaltest.NodeID.String(), portaltest.Pool, portaltest.Tags, portaltest.HA, strconv.Itoa(portaltest.Vmid)} {
				if strings.Contains(raw, leak) {
					t.Errorf("the body carries %q: %s", leak, raw)
				}
			}
		})
	}
}

// The usage rides on the list and the detail: rates from the two newest samples, null when the
// newest is stale or there is none, history oldest first and bounded, and the usage keys exactly.
func TestPortalUsageAndHistory(t *testing.T) {
	t.Parallel()
	now := time.Now()
	sample := func(ago time.Duration, cpu float64, disk, net int64) db.ListPortalVMLatestSamplesRow {
		return db.ListPortalVMLatestSamplesRow{SampleTime: now.Add(-ago), CpuUsage: cpu, MemUsed: 1 << 30, MemTotal: 2 << 30,
			DiskRead: disk, DiskWrite: disk / 2, NetIn: net, NetOut: net * 2}
	}
	carried := func(r db.ListPortalVMLatestSamplesRow) db.ListPortalVMLatestSamplesRow {
		r.DiskUnreported = true
		return r
	}
	tests := []struct {
		name    string
		samples []db.ListPortalVMLatestSamplesRow
		want    string // the usage object, or null
	}{
		{"rates between the two newest samples", []db.ListPortalVMLatestSamplesRow{sample(10*time.Second, 0.12, 5000, 300), sample(20*time.Second, 0.5, 4000, 100)},
			`{"cpu":0.12,"memory_used":1073741824,"memory_total":2147483648,"disk_read_bps":100,"disk_write_bps":50,"net_in_bps":20,"net_out_bps":40}`},
		{"a counter that went back reads as zero", []db.ListPortalVMLatestSamplesRow{sample(10*time.Second, 0.1, 100, 50), sample(20*time.Second, 0.1, 9000, 90)},
			`{"cpu":0.1,"memory_used":1073741824,"memory_total":2147483648,"disk_read_bps":0,"disk_write_bps":0,"net_in_bps":0,"net_out_bps":0}`},
		{"one sample has no rates", []db.ListPortalVMLatestSamplesRow{sample(10*time.Second, 0.2, 9000, 90)},
			`{"cpu":0.2,"memory_used":1073741824,"memory_total":2147483648,"disk_read_bps":0,"disk_write_bps":0,"net_in_bps":0,"net_out_bps":0}`},
		{"a carried-forward newest sample is skipped for the disk rates", []db.ListPortalVMLatestSamplesRow{
			carried(sample(10*time.Second, 0.1, 4000, 300)), sample(20*time.Second, 0.1, 4000, 100), sample(30*time.Second, 0.1, 3000, 0)},
			`{"cpu":0.1,"memory_used":1073741824,"memory_total":2147483648,"disk_read_bps":100,"disk_write_bps":50,"net_in_bps":20,"net_out_bps":40}`},
		{"a zero counter on a running guest is no reading", []db.ListPortalVMLatestSamplesRow{
			sample(10*time.Second, 0.1, 0, 300), sample(20*time.Second, 0.1, 4000, 100), sample(30*time.Second, 0.1, 3000, 0)},
			`{"cpu":0.1,"memory_used":1073741824,"memory_total":2147483648,"disk_read_bps":100,"disk_write_bps":50,"net_in_bps":20,"net_out_bps":40}`},
		{"a stale newest sample", []db.ListPortalVMLatestSamplesRow{sample(6*time.Minute, 0.2, 1, 1)}, `null`},
		{"no samples", nil, `null`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := &portaltest.Directory{On: true}
			id, m := f.Add()
			m.Row.TenureStartedAt = portaltest.T0
			for i := range tc.samples {
				tc.samples[i].VmID = m.VM.ID
			}
			f.SampleRows = map[uuid.UUID][]db.ListPortalVMLatestSamplesRow{m.VM.ID: tc.samples}
			app := portalApp(f, true, true, false, portal.MachineRead)
			for _, path := range []string{"/portal/machines/" + id.String(), "/portal/machines"} {
				_, body, raw := portalGet(t, app, path)
				if path == "/portal/machines" {
					body = body["items"].([]any)[0].(map[string]any)
				}
				if len(f.Windows) != 1 || f.Windows[0].VMID != m.VM.ID || !f.Windows[0].NotBefore.Equal(portaltest.T0) {
					t.Errorf("samples were asked for %v, want the guest bounded by the handover", f.Windows)
				}
				var want any
				_ = json.Unmarshal([]byte(tc.want), &want)
				if !reflect.DeepEqual(body["usage"], want) {
					t.Errorf("GET %s usage = %v, want %s (%s)", path, body["usage"], tc.want, raw)
				}
			}
		})
	}
}

func TestPortalHistory(t *testing.T) {
	t.Parallel()
	f := &portaltest.Directory{On: true}
	id, m := f.Add()
	t1 := portaltest.T0
	f.HistoryRows = map[uuid.UUID][]db.GetPortalVMHistoryRow{m.VM.ID: { // the query's order: newest first
		{BucketTime: t1.Add(30 * time.Second), Cpu: 0.2, MemUsed: 2e9},
		{BucketTime: t1, Cpu: 0.1, MemUsed: 1e9},
	}}
	moved := t1.Add(time.Minute)
	m.Row.TenureStartedAt = t1
	m.Row.MovedAt = pgtype.Timestamptz{Time: moved, Valid: true}
	app := portalApp(f, true, true, false, portal.MachineRead)
	_, _, raw := portalGet(t, app, "/portal/machines/"+id.String())
	if !f.HistoryNotBefore.Equal(moved) {
		t.Errorf("history was bounded by %v, want the move %v", f.HistoryNotBefore, moved)
	}
	var got struct{ History []map[string]any }
	if err := json.Unmarshal([]byte(strings.ReplaceAll(raw, `"history"`, `"History"`)), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.History) != 2 || got.History[0]["t"] != "2026-01-02T03:04:05Z" || got.History[1]["cpu"] != 0.2 || got.History[1]["memory_used"] != 2e9 {
		t.Errorf("history = %v, want the two points oldest first", got.History)
	}
	if len(got.History[0]) != 3 {
		t.Errorf("a history point has keys %v, want t, cpu, memory_used", got.History[0])
	}

	// A failed read leaves the answer: no usage, an empty history, never an error.
	f.UsageErr = errors.New("db down")
	status, body, raw := portalGet(t, app, "/portal/machines/"+id.String())
	if status != 200 || body["usage"] != nil || !strings.Contains(raw, `"history":[]`) {
		t.Errorf("failed read: %d %s, want 200 with usage null and history []", status, raw)
	}
}

// A detach's audit row says which guest replaced which, by which rule, and who asked.
func TestPortalDetachDetails(t *testing.T) {
	t.Parallel()
	user := uuid.New()
	details, err := portal.DetachAuditDetails(user, &portal.DetachedError{Vmid: 7, Rule: portal.RuleUIDChanged, OldUID: "a", NewUID: "b", OldType: "qemu", NewType: "qemu"})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(details, &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"vmid": float64(7), "reason": "guest_changed", "rule": "uid_changed", "old_uid": "a", "new_uid": "b",
		"old_type": "qemu", "new_type": "qemu", "requested_by": user.String(), "via": "portal"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("details = %v, want %v", got, want)
	}
}
