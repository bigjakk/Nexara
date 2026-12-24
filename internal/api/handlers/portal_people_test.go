package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/portal"
	"github.com/bigjakk/nexara/internal/portal/portaltest"
)

// peopleWorld is the invite service's in-memory world plus the member queries of the people
// routes, and the canned machine the gate resolves. begin restores the state when a change
// fails, as a rollback does; record collects the audit rows written after a commit.
type peopleWorld struct {
	*portaltest.InviteWorld
	dir      *portaltest.Directory
	m        *portaltest.Machine
	id       uuid.UUID
	caller   uuid.UUID
	opened   map[uuid.UUID]bool
	rows     []staffRecorded
	ownerErr error // what the owner read answers
}

// newPeopleWorld is a machine owned by owner@example.com. callerPerms nil: the caller is the
// owner; otherwise the caller is a member holding exactly those permissions.
func newPeopleWorld(callerPerms []string) *peopleWorld {
	iw := portaltest.NewInviteWorld()
	dir := &portaltest.Directory{On: true}
	id, m := dir.Add()
	iw.Machine, iw.Cluster = id, portaltest.ClusterID
	iw.Owner = iw.AddUser("owner@example.com", false)
	w := &peopleWorld{InviteWorld: iw, dir: dir, m: m, id: id, opened: map[uuid.UUID]bool{}}
	if callerPerms == nil {
		w.caller = iw.Owner
		return w
	}
	w.caller = w.member("caller@example.com", callerPerms...)
	m.Row.IsOwner, m.Row.MemberPermissions = false, callerPerms
	w.opened[w.caller] = true
	return w
}

// member adds an account to the machine with a stored set.
func (w *peopleWorld) member(email string, perms ...string) uuid.UUID {
	id := w.AddUser(email, false)
	w.Members[id] = perms
	return id
}

func (w *peopleWorld) email(id uuid.UUID) string {
	for _, u := range w.Users {
		if u.ID == id {
			return u.Email
		}
	}
	return ""
}

func (w *peopleWorld) handler() *PortalPeopleHandler {
	return &PortalPeopleHandler{
		q: w, mailer: w,
		deps: portal.InviteDeps{Config: w, Mailer: w, Now: w.Deps().Now},
		begin: func(_ context.Context, fn func(portalPeopleTx) error) error {
			restore := w.Snapshot()
			if err := fn(w); err != nil {
				restore()
				return err
			}
			return nil
		},
		record: func(_ fiber.Ctx, cluster, machine uuid.UUID, action string, details json.RawMessage) {
			w.rows = append(w.rows, staffRecorded{cluster, machine, action, string(details)})
		},
	}
}

func (w *peopleWorld) GetPortalAccess(_ context.Context, a db.GetPortalAccessParams) (db.GetPortalAccessRow, error) {
	row := w.m.Row
	switch perms, ok := w.Members[a.UserID]; {
	case a.UserID == w.Owner:
		row.IsOwner, row.MemberPermissions = true, nil
	case ok:
		row.IsOwner, row.MemberPermissions = false, perms
	default:
		return db.GetPortalAccessRow{}, pgx.ErrNoRows
	}
	return row, nil
}

func (w *peopleWorld) person(id uuid.UUID) (db.GetPortalPersonRow, bool) {
	perms, ok := w.Members[id]
	if !ok {
		return db.GetPortalPersonRow{}, false
	}
	r := db.GetPortalPersonRow{UserID: id, Email: w.email(id), Permissions: perms}
	r.FirstOpenedAt = pgtype.Timestamptz{Valid: w.opened[id]}
	return r, true
}

func (w *peopleWorld) GetPortalPerson(_ context.Context, a db.GetPortalPersonParams) (db.GetPortalPersonRow, error) {
	if r, ok := w.person(a.UserID); ok {
		return r, nil
	}
	return db.GetPortalPersonRow{}, pgx.ErrNoRows
}

func (w *peopleWorld) ListPortalPeople(context.Context, uuid.UUID) ([]db.ListPortalPeopleRow, error) {
	out := make([]db.ListPortalPeopleRow, 0, len(w.Members))
	for id := range w.Members {
		r, _ := w.person(id)
		out = append(out, db.ListPortalPeopleRow(r))
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Email) < strings.ToLower(out[j].Email) })
	return out, nil
}

func (w *peopleWorld) GetPortalMachineOwner(context.Context, uuid.UUID) (db.GetPortalMachineOwnerRow, error) {
	if w.ownerErr != nil {
		return db.GetPortalMachineOwnerRow{}, w.ownerErr
	}
	return db.GetPortalMachineOwnerRow{ID: w.Owner, Email: w.email(w.Owner)}, nil
}

func (w *peopleWorld) UpdatePortalMemberPermissions(_ context.Context, a db.UpdatePortalMemberPermissionsParams) (int64, error) {
	if _, ok := w.Members[a.UserID]; !ok {
		return 0, nil
	}
	w.Members[a.UserID] = a.Permissions
	return 1, nil
}

func (w *peopleWorld) RemovePortalMachineMember(_ context.Context, a db.RemovePortalMachineMemberParams) (int64, error) {
	if _, ok := w.Members[a.UserID]; !ok {
		return 0, nil
	}
	delete(w.Members, a.UserID)
	return 1, nil
}

// app mounts the six routes behind the real gate, as the registry does, for the world's caller.
func (w *peopleWorld) app(t *testing.T) *fiber.App {
	t.Helper()
	app := fiber.New(fiber.Config{ErrorHandler: portalErrorHandler})
	app.Use(func(c fiber.Ctx) error {
		c.Locals(LocalsAuthMethod, AuthMethodSession)
		c.Locals("user_id", w.caller)
		c.Locals(LocalsPortalLoader, PortalDirectory(w.dir))
		return c.Next()
	})
	h := w.handler()
	props := func() apischema.Properties {
		return apischema.Properties{
			"machine_id": {Type: apischema.String, Format: "uuid", Source: apischema.SourcePath},
			"user_id":    {Type: apischema.String, Format: "uuid", Source: apischema.SourcePath, Optional: true},
			"email":      {Type: apischema.String, Optional: true},
			"permissions": {
				Type: apischema.Array, Optional: true, Items: &apischema.Property{Type: apischema.String},
			},
		}
	}
	mount := func(method, suffix string, perm portal.Permission, fn func(fiber.Ctx, *apischema.Params) error) {
		app.Add([]string{method}, "/portal/machines/:machine_id"+suffix, RequirePortalPermission(perm),
			withRequestParams(t, props(), []string{"machine_id", "user_id"}, fn))
	}
	mount("GET", "/users", portal.UserRead, h.List)
	mount("POST", "/users", portal.UserCreate, h.Add)
	mount("PUT", "/users/:user_id", portal.UserUpdate, h.Update)
	mount("DELETE", "/users/:user_id", portal.UserDelete, h.Remove)
	mount("POST", "/users/:user_id/resend", portal.UserCreate, h.Resend)
	mount("DELETE", "/membership", portal.MachineRead, h.Leave)
	return app
}

func (w *peopleWorld) do(t *testing.T, method, suffix, body string) (int, string) {
	t.Helper()
	req := httptest.NewRequest(method, "/portal/machines/"+w.id.String()+suffix, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := w.app(t).Test(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, suffix, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(raw)
}

// A body that names a node, cluster, VMID, pool, tag, HA state or task is a leak.
func peopleLeaks(body string) []string {
	var out []string
	for _, s := range []string{
		portaltest.ClusterID.String(), portaltest.NodeID.String(), strconv.Itoa(portaltest.Vmid),
		portaltest.Pool, portaltest.Tags, portaltest.HA, "UPID", "pve-01",
	} {
		if strings.Contains(body, s) {
			out = append(out, s)
		}
	}
	return out
}

func peopleSlug(body string) string {
	var v struct {
		Error string `json:"error"` // a refusal the handler wrote
		Slug  string `json:"slug"`  // one the gate raised, as the test error handler renders it
	}
	_ = json.Unmarshal([]byte(body), &v)
	return v.Error + v.Slug
}

const (
	pStart  = "control.start"
	pRead   = "user.read"
	pCreate = "user.create"
	pUpdate = "user.update"
	pDelete = "user.delete"
)

// The list: the owner first, then members by address; status, is_you and can_manage follow the
// subset rule; invites_ready follows the portal's settings.
func TestPortalPeopleList(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		perms []string // the caller's; nil: the owner
		setup func(w *peopleWorld)
		want  []string // "email status can_manage is_you" in order
		ready bool
	}{
		{"as the owner", nil, func(w *peopleWorld) {
			w.opened[w.member("bob@example.com", pStart)] = true
			w.member("amy@example.com", pStart, pRead)
		}, []string{
			"owner@example.com active false true", "amy@example.com invited true false", "bob@example.com active true false",
		}, true},
		{"as a member: only those within their own set", []string{pRead, pStart}, func(w *peopleWorld) {
			w.member("bob@example.com", pStart)
			w.member("cat@example.com", "control.stop")
		}, []string{
			"owner@example.com active false false", "bob@example.com invited true false",
			"caller@example.com active false true", "cat@example.com invited false false",
		}, true},
		{"invites not set up", nil, func(w *peopleWorld) { w.Channel = nil }, []string{"owner@example.com active false true"}, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newPeopleWorld(tc.perms)
			tc.setup(w)
			status, raw := w.do(t, "GET", "/users", "")
			if status != 200 {
				t.Fatalf("status %d: %s", status, raw)
			}
			var got struct {
				Items []portalPersonJSON `json:"items"`
				Limit int                `json:"limit"`
				Ready bool               `json:"invites_ready"`
			}
			if err := json.Unmarshal([]byte(raw), &got); err != nil {
				t.Fatal(err)
			}
			lines := make([]string, 0, len(got.Items))
			for _, p := range got.Items {
				lines = append(lines, fmt.Sprintf("%s %s %v %v", p.Email, p.Status, p.CanManage, p.IsYou))
			}
			if !slices.Equal(lines, tc.want) || got.Limit != 5 || got.Ready != tc.ready {
				t.Errorf("people %q limit %d ready %v, want %q 5 %v", lines, got.Limit, got.Ready, tc.want, tc.ready)
			}
			if got.Items[0].Permissions == nil || len(got.Items[0].Permissions) != 18 {
				t.Errorf("the owner holds every checkbox permission, got %v", got.Items[0].Permissions)
			}
			if leaks := peopleLeaks(raw); len(leaks) > 0 {
				t.Errorf("the list carries %q", leaks)
			}
		})
	}
}

// Invite: the gate, the validation order, the subset rule on what is granted, the caps, and
// the fixed answers.
func TestPortalPeopleAdd(t *testing.T) {
	t.Parallel()
	body := func(email string, perms ...string) string {
		b, _ := json.Marshal(map[string]any{"email": email, "permissions": perms})
		return string(b)
	}
	tests := []struct {
		name   string
		perms  []string
		setup  func(w *peopleWorld)
		body   string
		status int
		slug   string
		check  func(t *testing.T, w *peopleWorld, raw string)
	}{
		{"owner invites", nil, nil, body("amy@example.com", pStart, pCreate), 200, "", func(t *testing.T, w *peopleWorld, raw string) {
			var got struct {
				Person portalPersonJSON `json:"person"`
				Mail   string           `json:"mail"`
			}
			_ = json.Unmarshal([]byte(raw), &got)
			if got.Mail != "sent" || got.Person.Status != "invited" || got.Person.Email != "amy@example.com" || !got.Person.CanManage ||
				!slices.Equal(got.Person.Permissions, []string{pStart, pRead, pCreate}) {
				t.Errorf("answer = %s", raw)
			}
			if len(w.rows) != 1 || w.rows[0].action != "portal_member_add" ||
				!strings.Contains(w.rows[0].details, `"via":"portal","vmid":`) || !strings.Contains(w.rows[0].details, `"target_user_id":"`+got.Person.ID.String()+`"`) ||
				strings.Contains(w.rows[0].details, "amy@") {
				t.Errorf("audit = %+v", w.rows)
			}
		}},
		{"the owner grants what the provider turned off", nil, func(w *peopleWorld) { w.m.Row.DeniedPermissions = []string{pStart} }, body("amy@example.com", pStart), 403, "not_grantable", nil},
		{"the owner, with inviting turned off", nil, func(w *peopleWorld) { w.m.Row.DeniedPermissions = []string{pCreate} }, body("amy@example.com"), 403, "", nil},
		{"a member grants within their own", []string{pCreate, pStart}, nil, body("amy@example.com", pStart), 200, "", nil},
		{"a member grants what they lack", []string{pCreate, pStart}, nil, body("amy@example.com", pStart, "control.stop"), 403, "not_grantable", nil},
		{"a member without user.create", []string{pRead}, nil, body("amy@example.com", pStart), 403, "", nil},
		{"unknown permission", nil, nil, body("amy@example.com", "root"), 422, "invalid_permissions", nil},
		{"machine.read is never stored", nil, nil, body("amy@example.com", "machine.read"), 422, "invalid_permissions", nil},
		{"not an address", nil, nil, body("amy", pStart), 422, "invalid_email", func(t *testing.T, _ *peopleWorld, raw string) {
			if !strings.Contains(raw, invalidEmailMessage) {
				t.Errorf("answer %s, want the one invalid_email sentence", raw)
			}
		}},
		{"already a member", nil, func(w *peopleWorld) { w.member("amy@example.com") }, body("AMY@example.com", pStart), 409, "already_member", nil},
		{"the owner", nil, nil, body("owner@example.com", pStart), 409, "already_member", nil},
		{"machine full", nil, func(w *peopleWorld) {
			for i := range portal.MaxPeopleLimit {
				w.member(fmt.Sprintf("p%d@example.com", i))
			}
		}, body("amy@example.com", pStart), 409, "too_many_people", nil},
		{"too many invites on the machine", nil, func(w *peopleWorld) { w.MachineInvites = portal.MaxInvitesPerHourMachine }, body("amy@example.com", pStart), 429, "too_many_invites", nil},
		{"an address that cannot be used reads like a malformed one", nil, func(w *peopleWorld) {
			w.AddUser("A@example.com", false)
			w.AddUser("a@EXAMPLE.com", false)
		}, body("a@example.COM", pStart), 422, "invalid_email", func(t *testing.T, _ *peopleWorld, raw string) {
			if !strings.Contains(raw, invalidEmailMessage) {
				t.Errorf("answer %s, want the one invalid_email sentence", raw)
			}
		}},
		{"too many invites", nil, func(w *peopleWorld) { w.Invites = portal.MaxInvitesPerHourMember }, body("amy@example.com", pStart), 429, "too_many_invites", nil},
		{"suspended", nil, func(w *peopleWorld) {
			w.m.Row.SuspendedAt = pgtype.Timestamptz{Time: portaltest.T0, Valid: true}
		}, body("amy@example.com", pStart), 409, "machine_suspended", nil},
		{"the mail fails", nil, func(w *peopleWorld) { w.SendErr = io.ErrClosedPipe }, body("amy@example.com", pStart), 200, "", func(t *testing.T, w *peopleWorld, raw string) {
			if !strings.Contains(raw, `"mail":"failed"`) || len(w.Members) != 1 {
				t.Errorf("answer %s, members %d: the person is added and the mail reported failed", raw, len(w.Members))
			}
		}},
		{"the caller lost the right since the gate", []string{pCreate}, func(w *peopleWorld) {
			// The gate's copy still says user.create; the database no longer does.
			w.Members[w.caller] = []string{pRead}
		}, body("amy@example.com"), 403, "", nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newPeopleWorld(tc.perms)
			if tc.setup != nil {
				tc.setup(w)
			}
			status, raw := w.do(t, "POST", "/users", tc.body)
			if status != tc.status || peopleSlug(raw) != tc.slug {
				t.Fatalf("status %d slug %q (%s), want %d %q", status, peopleSlug(raw), raw, tc.status, tc.slug)
			}
			if tc.check != nil {
				tc.check(t, w, raw)
			}
			if leaks := peopleLeaks(raw); len(leaks) > 0 {
				t.Errorf("the answer carries %q", leaks)
			}
		})
	}
}

// A new address, an existing account, a pending one and a deactivated one are answered with the
// same status, the same body (but the id) and the same audit shape: nothing shows which has an account.
func TestPortalPeopleAddSameAnswerForEveryAddress(t *testing.T) {
	t.Parallel()
	addresses := map[string]func(w *peopleWorld){
		"new@example.com":     func(*peopleWorld) {},
		"active@example.com":  func(w *peopleWorld) { w.AddUser("active@example.com", false) },
		"pending@example.com": func(w *peopleWorld) { w.AddUser("pending@example.com", true) },
		"inactive@example.com": func(w *peopleWorld) {
			w.AddUser("inactive@example.com", false)
			w.Users[len(w.Users)-1].IsActive = false
		},
	}
	norm := func(raw string, w *peopleWorld) string {
		var v map[string]any
		_ = json.Unmarshal([]byte(raw), &v)
		p := v["person"].(map[string]any)
		delete(p, "id")
		p["email"] = "masked"
		out, _ := json.Marshal(v)
		row := w.rows[0]
		var d map[string]any
		_ = json.Unmarshal([]byte(row.details), &d)
		delete(d, "target_user_id")
		delete(d, "machine_id")
		det, _ := json.Marshal(d)
		return string(out) + " " + row.action + " " + string(det)
	}
	var first string
	for _, email := range []string{"new@example.com", "active@example.com", "pending@example.com", "inactive@example.com"} {
		w := newPeopleWorld(nil)
		addresses[email](w)
		// Typed in capitals: neither the answer nor the list may show the spelling an account has.
		status, raw := w.do(t, "POST", "/users", `{"email":"`+strings.ToUpper(email)+`","permissions":["control.start"]}`)
		if status != 200 || len(w.rows) != 1 {
			t.Fatalf("%s: status %d (%s), audit rows %d", email, status, raw, len(w.rows))
		}
		if len(w.Sent) != 1 || !strings.Contains(raw, `"mail":"sent"`) {
			t.Errorf("%s: mail sent %+v, want one and the answer sent", email, w.Sent)
		}
		_, list := w.do(t, "GET", "/users", "")
		if !strings.Contains(raw, `"email":"`+email+`"`) || !strings.Contains(list, `"email":"`+email+`"`) {
			t.Errorf("%s: the answer %s or the list %s shows another spelling", email, raw, list)
		}
		got := norm(raw, w)
		if first == "" {
			first = got
		} else if got != first {
			t.Errorf("%s answers\n  %s\nthe first address answered\n  %s", email, got, first)
		}
	}
}

// With the mail server down every address answers failed alike, the deactivated one included.
func TestPortalPeopleAddMailDownForEveryAddress(t *testing.T) {
	t.Parallel()
	for _, email := range []string{"new@example.com", "active@example.com", "inactive@example.com"} {
		w := newPeopleWorld(nil)
		w.AddUser("active@example.com", false)
		w.AddUser("inactive@example.com", false)
		w.Users[len(w.Users)-1].IsActive = false
		w.SendErr = io.ErrClosedPipe
		status, raw := w.do(t, "POST", "/users", `{"email":"`+email+`","permissions":[]}`)
		if status != 200 || !strings.Contains(raw, `"mail":"failed"`) {
			t.Errorf("%s: status %d %s, want 200 and mail failed", email, status, raw)
		}
	}
}

// While invites are not set up every address is refused alike, whether or not it has an account.
func TestPortalPeopleAddNeedsInvitesForEveryAddress(t *testing.T) {
	t.Parallel()
	for _, email := range []string{"new@example.com", "active@example.com", "pending@example.com"} {
		w := newPeopleWorld(nil)
		w.AddUser("active@example.com", false)
		w.AddUser("pending@example.com", true)
		w.Channel = nil
		status, raw := w.do(t, "POST", "/users", `{"email":"`+email+`","permissions":[]}`)
		if status != 409 || peopleSlug(raw) != "invites_not_ready" || len(w.Members) != 0 {
			t.Errorf("%s: status %d %s, members %d, want 409 invites_not_ready and nobody added", email, status, raw, len(w.Members))
		}
	}
}

// Change and remove share the rules: nobody touches themselves or the owner, a member only
// someone within their own set and may give only what they hold.
func TestPortalPeopleUpdateAndRemove(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		method string
		perms  []string // the caller's; nil: the owner
		who    func(w *peopleWorld) uuid.UUID
		body   string
		status int
		slug   string
		after  []string // the target's stored set afterwards; nil: removed or untouched per check
		gone   bool
	}{
		{"owner changes a member", "PUT", nil, func(w *peopleWorld) uuid.UUID { return w.member("bob@example.com", pStart) },
			`{"permissions":["control.stop","snapshot.delete"]}`, 200, "", []string{"control.stop", "snapshot.read", "snapshot.delete"}, false},
		{"the owner gives a member what the provider turned off", "PUT", nil, func(w *peopleWorld) uuid.UUID {
			w.m.Row.DeniedPermissions = []string{"control.stop"}
			return w.member("bob@example.com", pStart)
		}, `{"permissions":["control.stop"]}`, 403, "not_grantable", []string{pStart}, false},
		{"a member changes one within their set", "PUT", []string{pUpdate, pStart, "control.stop"}, func(w *peopleWorld) uuid.UUID { return w.member("bob@example.com", pStart) },
			`{"permissions":["control.stop"]}`, 200, "", []string{"control.stop"}, false},
		{"a member grants beyond their own set", "PUT", []string{pUpdate, pStart}, func(w *peopleWorld) uuid.UUID { return w.member("bob@example.com", pStart) },
			`{"permissions":["control.stop"]}`, 403, "not_grantable", []string{pStart}, false},
		{"a member changes one who holds more", "PUT", []string{pUpdate, pStart}, func(w *peopleWorld) uuid.UUID { return w.member("bob@example.com", pStart, "control.stop") },
			`{"permissions":["control.start"]}`, 403, "not_allowed", []string{pStart, "control.stop"}, false},
		{"oneself", "PUT", []string{pUpdate}, func(w *peopleWorld) uuid.UUID { return w.caller }, `{"permissions":["user.update"]}`, 403, "not_allowed", []string{pUpdate}, false},
		{"the owner", "PUT", []string{pUpdate}, func(w *peopleWorld) uuid.UUID { return w.Owner }, `{"permissions":[]}`, 403, "not_allowed", nil, false},
		{"not on the machine", "PUT", nil, func(*peopleWorld) uuid.UUID { return uuid.New() }, `{"permissions":[]}`, 404, "person_not_found", nil, false},
		{"unknown permission", "PUT", nil, func(w *peopleWorld) uuid.UUID { return w.member("bob@example.com") }, `{"permissions":["x"]}`, 422, "invalid_permissions", []string{}, false},
		{"update needs user.update", "PUT", []string{pDelete}, func(w *peopleWorld) uuid.UUID { return w.member("bob@example.com") }, `{"permissions":[]}`, 403, "", []string{}, false},

		{"owner removes a member", "DELETE", nil, func(w *peopleWorld) uuid.UUID { return w.member("bob@example.com", pStart) }, "", 204, "", nil, true},
		{"a member removes one within their set", "DELETE", []string{pDelete, pStart}, func(w *peopleWorld) uuid.UUID { return w.member("bob@example.com", pStart) }, "", 204, "", nil, true},
		{"a member removes one who holds more", "DELETE", []string{pDelete}, func(w *peopleWorld) uuid.UUID { return w.member("bob@example.com", pStart) }, "", 403, "not_allowed", []string{pStart}, false},
		{"remove oneself", "DELETE", []string{pDelete}, func(w *peopleWorld) uuid.UUID { return w.caller }, "", 403, "not_allowed", []string{pDelete}, false},
		{"remove the owner", "DELETE", []string{pDelete}, func(w *peopleWorld) uuid.UUID { return w.Owner }, "", 403, "not_allowed", nil, false},
		{"remove while the machine is suspended", "DELETE", nil, func(w *peopleWorld) uuid.UUID {
			w.m.Row.SuspendedAt = pgtype.Timestamptz{Time: portaltest.T0, Valid: true}
			return w.member("bob@example.com", pStart)
		}, "", 204, "", nil, true},
		{"change while the machine is suspended", "PUT", nil, func(w *peopleWorld) uuid.UUID {
			w.m.Row.SuspendedAt = pgtype.Timestamptz{Time: portaltest.T0, Valid: true}
			return w.member("bob@example.com", pStart)
		}, `{"permissions":[]}`, 409, "machine_suspended", []string{pStart}, false},
		{"remove a stranger", "DELETE", nil, func(*peopleWorld) uuid.UUID { return uuid.New() }, "", 404, "person_not_found", nil, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newPeopleWorld(tc.perms)
			id := tc.who(w)
			_, was := w.Members[id]
			status, raw := w.do(t, tc.method, "/users/"+id.String(), tc.body)
			if status != tc.status || peopleSlug(raw) != tc.slug {
				t.Fatalf("status %d slug %q (%s), want %d %q", status, peopleSlug(raw), raw, tc.status, tc.slug)
			}
			stored, there := w.Members[id]
			if there != (was && !tc.gone) || (tc.after != nil && !slices.Equal(stored, tc.after)) {
				t.Errorf("stored %v (on the machine %v), want %v (gone %v)", stored, there, tc.after, tc.gone)
			}
			wantAudit := status < 300
			var last db.InsertAuditLogParams
			if n := len(w.Audits); n > 0 {
				last = w.Audits[n-1]
			}
			if wantAudit {
				action := map[string]string{"PUT": "portal_member_update", "DELETE": "portal_member_remove"}[tc.method]
				d := string(last.Details)
				if last.Action != action || !strings.Contains(d, `"via":"portal","vmid":`) || !strings.Contains(d, `"target_user_id":"`+id.String()+`"`) || strings.Contains(d, "@example.com") {
					t.Errorf("audit = %s %s", last.Action, d)
				}
				if tc.method == "PUT" && (!strings.Contains(d, `"old_permissions"`) || !strings.Contains(d, `"new_permissions"`)) {
					t.Errorf("an update records the old and the new set: %s", d)
				}
			} else if len(w.Audits) != 0 {
				t.Errorf("a refused change wrote audit rows: %+v", w.Audits)
			}
			if leaks := peopleLeaks(raw); len(leaks) > 0 {
				t.Errorf("the answer carries %q", leaks)
			}
		})
	}
}

// A member leaves, even from a suspended machine; the owner cannot.
func TestPortalPeopleLeave(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		perms  []string
		setup  func(w *peopleWorld)
		status int
		slug   string
	}{
		{"a member leaves", []string{pStart}, nil, 204, ""},
		{"from a suspended machine", []string{pStart}, func(w *peopleWorld) {
			w.m.Row.SuspendedAt = pgtype.Timestamptz{Time: portaltest.T0, Valid: true}
		}, 204, ""},
		{"the owner", nil, nil, 409, "is_owner"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newPeopleWorld(tc.perms)
			if tc.setup != nil {
				tc.setup(w)
			}
			status, raw := w.do(t, "DELETE", "/membership", "")
			if status != tc.status || peopleSlug(raw) != tc.slug {
				t.Fatalf("status %d (%s), want %d %q", status, raw, tc.status, tc.slug)
			}
			_, there := w.Members[w.caller]
			if tc.status == 204 && there {
				t.Errorf("caller still on the machine: %v", there)
			}
			if tc.status == 204 && (len(w.Audits) != 1 || w.Audits[0].Action != "portal_member_leave" || !strings.Contains(string(w.Audits[0].Details), `"via":"portal","vmid":`)) {
				t.Errorf("audit = %+v", w.Audits)
			}
		})
	}
}

// Resend: only for a person who has not opened the machine; a pending account gets a new link
// and the old one is spent, an existing one the access notice.
func TestPortalPeopleResend(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		perms  []string
		setup  func(w *peopleWorld) uuid.UUID
		status int
		slug   string
		links  int
	}{
		{"a pending account", nil, func(w *peopleWorld) uuid.UUID {
			id := w.AddUser("amy@example.com", true)
			w.Members[id] = []string{pStart}
			return id
		}, 200, "", 1},
		{"an existing account that has not opened the machine", []string{pCreate, pStart}, func(w *peopleWorld) uuid.UUID {
			return w.member("amy@example.com", pStart)
		}, 200, "", 0},
		{"someone who holds more than the caller", []string{pCreate}, func(w *peopleWorld) uuid.UUID {
			return w.member("amy@example.com", pStart)
		}, 403, "not_allowed", 0},
		{"one who opened it", nil, func(w *peopleWorld) uuid.UUID {
			id := w.member("amy@example.com", pStart)
			w.opened[id] = true
			return id
		}, 409, "not_invited", 0},
		{"the owner", nil, func(w *peopleWorld) uuid.UUID { return w.Owner }, 409, "not_invited", 0},
		{"a stranger", nil, func(*peopleWorld) uuid.UUID { return uuid.New() }, 404, "person_not_found", 0},
		{"a stranger while the owner cannot be read", nil, func(w *peopleWorld) uuid.UUID { w.ownerErr = io.ErrClosedPipe; return uuid.New() }, 503, "", 0},
		{"without user.create", []string{pRead}, func(w *peopleWorld) uuid.UUID { return w.member("amy@example.com") }, 403, "", 0},
		{"invites not set up", nil, func(w *peopleWorld) uuid.UUID { w.Channel = nil; return w.member("amy@example.com") }, 409, "invites_not_ready", 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newPeopleWorld(tc.perms)
			id := tc.setup(w)
			status, raw := w.do(t, "POST", "/users/"+id.String()+"/resend", "")
			if status != tc.status || peopleSlug(raw) != tc.slug {
				t.Fatalf("status %d (%s), want %d %q", status, raw, tc.status, tc.slug)
			}
			if status != 200 {
				if len(w.Sent) != 0 {
					t.Errorf("a refused resend sent mail: %+v", w.Sent)
				}
				return
			}
			links := 0
			for _, m := range w.Sent {
				if strings.Contains(m.Msg.Text, "/setup#token=") {
					links++
				}
			}
			if raw != `{"mail":"sent"}` || len(w.Sent) != 1 || links != tc.links || len(w.Superseded) != tc.links {
				t.Errorf("answer %s, mails %d, links %d, spent %d; want one mail with %d link", raw, len(w.Sent), links, len(w.Superseded), tc.links)
			}
			if len(w.rows) != 1 || w.rows[0].action != "portal_invite_resend" || !strings.Contains(w.rows[0].details, `"target_user_id":"`+id.String()+`"`) {
				t.Errorf("audit = %+v", w.rows)
			}
		})
	}
}

type readdressedPeople struct {
	*peopleWorld
	id uuid.UUID
}

func (w readdressedPeople) LockPortalInviter(_ context.Context, key string) error {
	readdress(w.InviteWorld, w.id, key)
	return nil
}

// The customer's resend: as TestPortalStaffResendOfAChangedAddress.
func TestPortalPeopleResendOfAChangedAddress(t *testing.T) {
	t.Parallel()
	w := newPeopleWorld(nil)
	id := w.AddUser("amy@example.com", true)
	w.Members[id] = []string{pStart}
	h := w.handler()
	h.begin = func(_ context.Context, fn func(portalPeopleTx) error) error { return fn(readdressedPeople{w, id}) }
	app := fiber.New(fiber.Config{ErrorHandler: portalErrorHandler})
	app.Use(func(c fiber.Ctx) error {
		c.Locals(LocalsAuthMethod, AuthMethodSession)
		c.Locals("user_id", w.caller)
		c.Locals(LocalsPortalLoader, PortalDirectory(w.dir))
		return c.Next()
	})
	props := apischema.Properties{
		"machine_id": {Type: apischema.String, Format: "uuid", Source: apischema.SourcePath},
		"user_id":    {Type: apischema.String, Format: "uuid", Source: apischema.SourcePath},
	}
	app.Post("/:machine_id/:user_id", RequirePortalPermission(portal.UserCreate),
		withRequestParams(t, props, []string{"machine_id", "user_id"}, h.Resend))
	users := len(w.Users)
	resp, err := app.Test(httptest.NewRequest("POST", "/"+w.id.String()+"/"+id.String(), nil))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 404 || peopleSlug(string(raw)) != "person_not_found" || len(w.Users) != users || len(w.Sent) != 0 {
		t.Errorf("status %d %s, %d accounts (want %d), %d mails", resp.StatusCode, raw, len(w.Users), users, len(w.Sent))
	}
}
