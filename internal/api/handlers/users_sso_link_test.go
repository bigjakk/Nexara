package handlers

import (
	"context"
	"encoding/json"
	"errors"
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
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/auth"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// TestResetSSOLink_ClearsTheLinkAndEndsTheSessionsInOneTransaction: an administrator's
// reset — of one account, or of every SSO account at once — clears a linked account's
// identity and ends its sessions, audited without the identity; a reset that cannot end
// the sessions changes nothing; an account with no link, and the caller's own, are
// refused.
func TestResetSSOLink_ClearsTheLinkAndEndsTheSessionsInOneTransaction(t *testing.T) {
	t.Parallel()
	linked := func(s *epochStore) {
		for _, u := range s.users {
			if u.Email == epochLoginEmail {
				u.AuthSource, u.OidcIssuer, u.OidcSubject = "oidc", epochIssuer, epochSubject
			}
		}
	}
	bound := func(s *epochStore) {
		for _, u := range s.users {
			if u.Email == epochLoginEmail {
				u.AuthSource, u.LdapConfigID, u.LdapEntryID = "ldap", pgtype.UUID{Bytes: uuid.New(), Valid: true}, entryOfCarol
			}
		}
	}
	for _, tc := range []struct {
		name      string
		tweak     func(*epochStore)
		self      bool
		all       bool // DELETE /oidc/links
		directory bool // DELETE /users/:id/directory-link
		want      int
	}{
		{name: "a linked SSO account", tweak: linked, want: http.StatusOK},
		{name: "a bound directory account", tweak: bound, directory: true, want: http.StatusOK},
		{name: "every linked account at once", tweak: linked, all: true, want: http.StatusOK},
		{name: "the sessions cannot be ended", want: http.StatusInternalServerError, tweak: func(s *epochStore) {
			linked(s)
			s.failOn["RevokeAllUserSessions"] = errors.New("revoke failed")
		}},
		{name: "an account with no link", want: http.StatusBadRequest},
		{name: "the caller's own", tweak: linked, self: true, want: http.StatusForbidden},
		{name: "the caller's own directory link", tweak: bound, directory: true, self: true, want: http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newDeactivationFixture(t, epochOptions{}, tc.tweak)
			acting := f.admin.ID
			if tc.self {
				acting = f.target.ID
			}
			before := f.a.store.user(f.target.ID)
			path, action, resource := "/users/"+f.target.ID.String()+"/sso-link", "user_sso_link_reset", f.target.ID.String()
			if tc.all {
				path, action, resource = "/oidc/links", "oidc_links_reset", "links"
			}
			if tc.directory {
				path, action = "/users/"+f.target.ID.String()+"/directory-link", "user_directory_link_reset"
			}
			resp := f.a.send(t, http.MethodDelete, path, "",
				map[string]string{"X-Test-Acting-User": acting.String()}, 20*time.Second)
			if resp.StatusCode != tc.want {
				t.Fatalf("status = %d, want %d", resp.StatusCode, tc.want)
			}

			u, live := f.a.store.user(f.target.ID), f.a.store.liveSessionsOf(f.target.ID)
			if tc.want != http.StatusOK {
				if u.OidcSubject != before.OidcSubject || u.LdapEntryID != before.LdapEntryID || len(live) != 2 || len(f.a.store.auditActions()) != 0 {
					t.Errorf("subject %q, %d live sessions, audits %v; want all as before", u.OidcSubject, len(live), f.a.store.auditActions())
				}
				return
			}
			if u.OidcIssuer != "" || u.OidcSubject != "" || u.LdapConfigID.Valid || u.LdapEntryID != "" || len(live) != 0 || u.AuthEpoch != before.AuthEpoch+1 {
				t.Errorf("issuer %q subject %q, %d live sessions, epoch %d; want cleared, none, %d",
					u.OidcIssuer, u.OidcSubject, len(live), u.AuthEpoch, before.AuthEpoch+1)
			}
			for _, s := range f.session {
				if f.a.redis.Exists("nexara:session:" + s.ID.String()) {
					t.Errorf("the Redis row of revoked session %v is still there", s.ID)
				}
			}
			rows, details := f.a.store.auditRowsWritten(), f.a.store.auditDetailsWritten()
			if len(rows) != 1 || rows[0].action != action || rows[0].resourceID != resource ||
				rows[0].actor != f.admin.ID || strings.Contains(details[0], epochSubject) || strings.Contains(details[0], entryOfCarol) {
				t.Errorf("audit %v %v; want one %s of %s, without the subject", rows, details, action, resource)
			}
		})
	}
}

// The users list carries each account's count of active portal machines, for the Portal badge.
func TestUserList_CountsPortalMachines(t *testing.T) {
	t.Parallel()
	f := newDeactivationFixture(t, epochOptions{}, nil)
	f.a.store.portal.machines = map[uuid.UUID]int64{f.target.ID: 2}
	resp := f.a.send(t, http.MethodGet, "/users", "", map[string]string{"X-Test-Acting-User": f.admin.ID.String(), "X-Test-Acting-Role": "admin"}, 20*time.Second)
	var body struct {
		Items []struct {
			ID             uuid.UUID `json:"id"`
			PortalMachines int64     `json:"portal_machines"`
		} `json:"items"`
	}
	raw, _ := io.ReadAll(resp.Body)
	if err := json.Unmarshal(raw, &body); err != nil || len(body.Items) != 2 {
		t.Fatalf("%d %s: %v", resp.StatusCode, raw, err)
	}
	for _, it := range body.Items {
		if want := map[bool]int64{true: 2, false: 0}[it.ID == f.target.ID]; it.PortalMachines != want {
			t.Errorf("portal_machines of %s = %d, want %d", it.ID, it.PortalMachines, want)
		}
	}
}

// TestUserList_SaysWhichAccountsAreLinkedOnlyToAUserManager: sso_linked names the
// unclaimed SSO accounts, and a service user's key use says which keys are in use, so a caller
// without manage:user (a Viewer) gets no such field.
func TestUserList_SaysWhichAccountsAreLinkedOnlyToAUserManager(t *testing.T) {
	t.Parallel()
	for role, want := range map[string]bool{"admin": true, "viewer": false} {
		f := newDeactivationFixture(t, epochOptions{}, func(s *epochStore) { s.byEmail(epochLoginEmail).AuthSource = authSourceService })
		resp := f.a.send(t, http.MethodGet, "/users", "",
			map[string]string{"X-Test-Acting-User": f.admin.ID.String(), "X-Test-Acting-Role": role}, 20*time.Second)
		raw, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK || strings.Contains(string(raw), `"sso_linked"`) != want || strings.Contains(string(raw), `"portal_machines"`) != want ||
			strings.Contains(string(raw), `"api_key_count":1`) != want {
			t.Errorf("%s: %d %s; want sso_linked, portal_machines and the service user's api_key_count present %t", role, resp.StatusCode, raw, want)
		}
	}
}

// machineCountDBTX answers the count of portal machines the way its SQL does: only machines in the
// clusters the scope arguments name (nil: every cluster), a VM by the VM list, a container by the other.
type machineCountDBTX struct {
	*auditRowsDBTX
	machines []countedMachine
}

type countedMachine struct {
	cluster   uuid.UUID
	container bool
}

func (d *machineCountDBTX) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	if !strings.Contains(sql, "-- name: CountPortalMachinesByUser ") {
		return d.auditRowsDBTX.Query(ctx, sql, args...)
	}
	in := func(list []uuid.UUID, id uuid.UUID) bool { return list == nil || slices.Contains(list, id) }
	var n int64
	for _, m := range d.machines {
		kind := args[2].([]uuid.UUID)
		if m.container {
			kind = args[1].([]uuid.UUID)
		}
		if in(args[0].([]uuid.UUID), m.cluster) && in(kind, m.cluster) {
			n++
		}
	}
	var rows []any
	for _, id := range args[3].([]uuid.UUID) {
		rows = append(rows, db.CountPortalMachinesByUserRow{UserID: id, Machines: n})
	}
	return &structRows{rows: rows}, nil
}

// The users list counts only the machines the caller manages through the portal and may view as their kind.
func TestUserList_PortalCountFollowsTheCallersScope(t *testing.T) {
	t.Parallel()
	c1, c2 := uuid.New(), uuid.New()
	global := func(a, r string) auth.ScopedPermission {
		return auth.ScopedPermission{Action: a, Resource: r, ScopeType: "global"}
	}
	for _, tc := range []struct {
		name  string
		perms []auth.ScopedPermission
		want  int64
	}{
		{"everything", []auth.ScopedPermission{global("manage", "portal"), global("view", "vm"), global("view", "container")}, 3},
		{"one cluster", []auth.ScopedPermission{{Action: "manage", Resource: "portal", ScopeType: "cluster", ScopeID: c1.String()}, global("view", "vm"), global("view", "container")}, 2},
		{"no view of containers", []auth.ScopedPermission{global("manage", "portal"), global("view", "vm")}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			user := db.ListUsersWithRolesRow{ID: uuid.New(), Email: "alice@example.com"}
			dbtx := &machineCountDBTX{auditRowsDBTX: &auditRowsDBTX{rowsFor: map[string][]any{"ListUsersWithRoles": {user}}}}
			dbtx.machines = append(dbtx.machines, []countedMachine{{c1, false}, {c1, true}, {c2, false}}...)
			h := &UserHandler{queries: db.New(dbtx)}
			app := fiber.New()
			app.Use(func(c fiber.Ctx) error {
				c.Locals("user_id", uuid.New())
				c.Locals("rbac_engine", &permsEngine{perms: tc.perms})
				return c.Next()
			})
			app.Get("/users", withRequestParams(t, apischema.Properties{}, nil, h.List))
			resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/users", nil))
			if err != nil {
				t.Fatal(err)
			}
			var body struct {
				Items []struct {
					PortalMachines int64 `json:"portal_machines"`
				} `json:"items"`
			}
			raw, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if err := json.Unmarshal(raw, &body); err != nil || len(body.Items) != 1 || body.Items[0].PortalMachines != tc.want {
				t.Errorf("%d %s: want %d machines counted", resp.StatusCode, raw, tc.want)
			}
		})
	}
}
