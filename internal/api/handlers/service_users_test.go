package handlers

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	db "github.com/bigjakk/nexara/internal/db/generated"
)

func TestCreateServiceUser(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, body string
		status     int
		roles      int
	}{
		{"with a role", `{"name":"backup-bot","rbac_role":"viewer"}`, http.StatusCreated, 1},
		{"with none", `{"name":"backup-bot","display_name":"Backup checks"}`, http.StatusCreated, 0},
		{"a name in use, whatever its case", `{"name":"directory-user"}`, http.StatusConflict, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newDeactivationFixture(t, epochOptions{}, func(s *epochStore) { s.byEmail(epochLoginEmail).Email = "Directory-User" })
			resp := f.a.send(t, http.MethodPost, "/service-users", tc.body, map[string]string{"X-Test-Acting-User": f.admin.ID.String()}, 20*time.Second)
			body := authRequireStatus(t, resp, tc.status)
			if tc.status != http.StatusCreated {
				if got := f.a.store.auditActions(); len(got) != 0 {
					t.Errorf("audit = %v, want none for a refusal", got)
				}
				return
			}
			u := f.a.store.byEmail("backup-bot")
			if u == nil || body["id"] != u.ID.String() || body["auth_source"] != "service" || len(body["roles"].([]any)) != tc.roles {
				t.Errorf("answer %v for account %+v", body, u)
			}
			if want := map[int]string{1: "backup-bot", 0: "Backup checks"}[tc.roles]; body["display_name"] != want {
				t.Errorf("display_name = %v, want %q", body["display_name"], want)
			}
			if got := f.a.store.named("AssignUserRole"); len(got) != tc.roles || tc.roles == 1 && (got[0].args[1] != viewerRoleID || !got[0].inTx) {
				t.Errorf("roles assigned: %+v, want %d Viewer, in the transaction", got, tc.roles)
			}
			if got := f.a.store.auditActions(); !slices.Equal(got, []string{"service_user_created"}) {
				t.Errorf("audit = %v", got)
			}
		})
	}
}

// Whoever holds a key acts as its owner: only a service user's can be made for it, and one with
// a role that manage:user cannot hand out takes manage:role.
func TestCreateForServiceUser(t *testing.T) {
	t.Parallel()
	viewer, operator := viewerRoleID, uuid.New()
	manager := []string{"manage:user"}
	for _, tc := range []struct {
		name   string
		source string
		roles  []uuid.UUID
		grants []string
		status int
	}{
		{"no role", "service", nil, manager, http.StatusCreated},
		{"Viewer", "service", []uuid.UUID{viewer}, manager, http.StatusCreated},
		{"another role, without manage:role", "service", []uuid.UUID{viewer, operator}, manager, http.StatusForbidden},
		{"another role", "service", []uuid.UUID{viewer, operator}, []string{"manage:user", "manage:role"}, http.StatusCreated},
		{"without manage:user", "service", nil, []string{"manage:role", "manage:api_key"}, http.StatusForbidden},
		{"a person's account", "local", nil, []string{"manage:user", "manage:role"}, http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newDeactivationFixture(t, epochOptions{engine: newGrantEngine(tc.grants...)}, func(s *epochStore) {
				u := s.byEmail(epochLoginEmail)
				u.AuthSource = tc.source
				var rows []db.ListUserRolesRow
				for _, r := range tc.roles {
					rows = append(rows, db.ListUserRolesRow{UserID: u.ID, RoleID: r})
				}
				s.userRoles = map[uuid.UUID][]db.ListUserRolesRow{u.ID: rows}
			})
			resp := f.a.send(t, http.MethodPost, "/service-users/"+f.target.ID.String()+"/api-keys", `{"name":"ci"}`,
				map[string]string{"X-Test-Acting-User": f.admin.ID.String()}, 20*time.Second)
			body := authRequireStatus(t, resp, tc.status)
			made := f.a.store.named("CreateAPIKey")
			if tc.status != http.StatusCreated {
				if len(made) != 0 {
					t.Errorf("a refused request made a key: %+v", made)
				}
				return
			}
			key, _ := body["key"].(string)
			if len(made) != 1 || made[0].args[0] != f.target.ID || !strings.HasPrefix(key, APIKeyTokenPrefix) {
				t.Fatalf("made %+v, answered %q; want one key of the service user's", made, key)
			}
			details := f.a.store.auditDetailsWritten()
			if got := f.a.store.auditActions(); !slices.Equal(got, []string{"api_key_created"}) ||
				!strings.Contains(details[0], f.target.ID.String()) || strings.Contains(details[0], key) {
				t.Errorf("audit = %v %v, want one row naming the owner and never the key", got, details)
			}
		})
	}
}
