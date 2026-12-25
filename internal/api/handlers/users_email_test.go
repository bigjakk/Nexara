package handlers

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	db "github.com/bigjakk/nexara/internal/db/generated"
)

// Whoever receives an account's password links controls it: who may give it a new address.
func TestRequireEmailChange(t *testing.T) {
	t.Parallel()
	machine := []db.ListPortalPlacesOfRow{{ClusterID: uuid.New(), GuestType: "lxc"}}
	handover := []string{"manage:portal", "view:container", "execute:container", "console:container", "manage:container", "delete:container"}
	for _, tc := range []struct {
		name   string
		facts  emailFacts
		grants []string
		status int // 200 is allowed
	}{
		{"an account that holds nothing", emailFacts{}, nil, 200},
		{"a role, without manage:role", emailFacts{privileged: true}, []string{"manage:portal"}, 403},
		{"a role", emailFacts{privileged: true}, []string{"manage:role"}, 200},
		{"a pending account, without manage:portal", emailFacts{pending: true}, []string{"manage:role"}, 403},
		{"a pending account", emailFacts{pending: true}, []string{"manage:portal"}, 200},
		{"a machine", emailFacts{places: machine}, handover, 200},
		{"a machine, without one of its kind's permissions", emailFacts{places: machine}, handover[:5], 403},
		{"a machine, without manage:portal", emailFacts{places: machine}, handover[1:], 403},
		{"a machine, manage:portal on its cluster only", emailFacts{places: machine},
			append([]string{"manage:portal@" + machine[0].ClusterID.String()}, handover[1:]...), 403},
		{"a machine and a role, without manage:role", emailFacts{privileged: true, places: machine}, handover, 403},
		{"no permission engine", emailFacts{privileged: true}, nil, 500},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			app := fiber.New()
			var err error
			app.Get("/", func(c fiber.Ctx) error {
				c.Locals("user_id", uuid.New())
				if tc.status != 500 {
					c.Locals("rbac_engine", newGrantEngine(tc.grants...))
				}
				err = requireEmailChange(c, tc.facts)
				return nil
			})
			if _, terr := app.Test(httptest.NewRequest(http.MethodGet, "/", nil)); terr != nil {
				t.Fatal(terr)
			}
			var fe *fiber.Error
			switch {
			case tc.status == 200:
				if err != nil {
					t.Errorf("refused: %v", err)
				}
			case !errors.As(err, &fe) || fe.Code != tc.status:
				t.Errorf("err = %v, want %d", err, tc.status)
			case tc.status == 403 && fe.Message != emailForbiddenMessage:
				t.Errorf("message = %q", fe.Message)
			}
		})
	}
}

// The route's wiring: the change, the links and the sessions go in one transaction and
// both audit rows are written; a refusal changes nothing.
func TestUsersUpdate_Email(t *testing.T) {
	t.Parallel()
	// The target gets a role once the account is locked: the check is out of date.
	roleGiven := func(s *epochStore) {
		s.after["LockUserForDelete"] = func(s *epochStore) { s.byEmail(epochLoginEmail).Role = "admin" }
	}
	// A machine is given to the account between the permission check and the lock.
	machineGiven := func(s *epochStore) {
		s.after["LockUserForDelete"] = func(s *epochStore) {
			id := s.byEmail(epochLoginEmail).ID
			s.places = map[uuid.UUID][]db.ListPortalPlacesOfRow{id: {{ClusterID: uuid.New(), GuestType: "qemu"}}}
		}
	}
	pending := func(s *epochStore) { s.byEmail(epochLoginEmail).PasswordHash = "" }
	managerOnly := epochOptions{engine: newGrantEngine("manage:user")}
	admin := func(s *epochStore) { s.byEmail(epochLoginEmail).Role = "admin" }
	for _, tc := range []struct {
		name, body, code string
		status           int
		changed          bool
		audit            []string
		opts             epochOptions
		tweak            func(*epochStore)
	}{
		{"with a name", `{"email":" new@example.com ","display_name":"A"}`, "", http.StatusOK, true,
			[]string{userEmailChangedAction, "user_updated"}, epochOptions{}, nil},
		{"unchanged", `{"email":"` + epochLoginEmail + `"}`, "", http.StatusOK, false, nil, epochOptions{}, nil},
		{"taken in other capitals", `{"email":"ADMIN@example.com"}`, "email_taken", http.StatusConflict, false, nil, epochOptions{}, nil},
		{"not an address", `{"email":"A <a@example.com>"}`, "invalid_email", http.StatusUnprocessableEntity, false, nil, epochOptions{}, nil},
		{"an admin's, by a user manager", `{"email":"new@example.com"}`, "", http.StatusForbidden, false, nil, managerOnly, admin},
		{"a full-width look-alike", `{"email":"ａlice@example.com"}`, "invalid_email", http.StatusUnprocessableEntity, false, nil, epochOptions{}, nil},
		{"malformed, on an account the caller may not change", `{"email":"A <a@example.com>"}`, "invalid_email", http.StatusUnprocessableEntity, false, nil, managerOnly, admin},
		{"a pending account", `{"email":"new@example.com","display_name":"A"}`, "", http.StatusOK, true,
			[]string{userEmailChangedAction, "user_updated"}, epochOptions{}, pending},
		{"a pending account's, repeated", `{"email":"` + epochLoginEmail + `"}`, "", http.StatusOK, false, nil, epochOptions{}, pending},
		{"a machine given meanwhile", `{"email":"new@example.com"}`, "account_changed", http.StatusConflict, false, nil, epochOptions{}, machineGiven},
		{"a role given meanwhile", `{"email":"new@example.com"}`, "account_changed", http.StatusConflict, false, nil, epochOptions{}, roleGiven},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newDeactivationFixture(t, tc.opts, func(s *epochStore) {
				s.byEmail(epochAdminEmail).Email = "admin@example.com"
				if tc.tweak != nil {
					tc.tweak(s)
				}
			})
			body := authRequireStatus(t, f.put(t, tc.body), tc.status)
			if tc.code != "" && body["error"] != tc.code {
				t.Errorf("error = %v, want %s", body["error"], tc.code)
			}
			u := f.a.store.user(f.target.ID)
			if want := tc.status == http.StatusOK && u.PasswordHash == ""; (body["invite_needed"] == true) != want {
				t.Errorf("invite_needed = %v, want %t", body["invite_needed"], want)
			}
			live := len(f.a.store.liveSessionsOf(f.target.ID))
			if tc.changed && (u.Email != "new@example.com" || u.DisplayName != "A" || live != 0 || u.AuthEpoch != f.target.AuthEpoch+1) ||
				!tc.changed && (u.Email != f.target.Email || live != 2) {
				t.Errorf("email %q, name %q, epoch %d, %d live sessions; want changed=%t", u.Email, u.DisplayName, u.AuthEpoch, live, tc.changed)
			}
			if got := f.a.store.auditActions(); !slices.Equal(got, tc.audit) {
				t.Errorf("audit = %v, want %v", got, tc.audit)
			}
			if spent := f.a.store.named("SupersedePendingSetupTokens"); tc.changed && (len(spent) != 1 || !spent[0].inTx) {
				t.Errorf("the links were spent %d times, want once, in the transaction", len(spent))
			}
		})
	}
}

// An account's own address: an API key may not, a sign-in may.
func TestUsersUpdate_OwnEmail(t *testing.T) {
	t.Parallel()
	for header, status := range map[string]int{"X-Test-API-Key": http.StatusForbidden, "X-Test-Session": http.StatusOK} {
		f := newDeactivationFixture(t, epochOptions{}, nil)
		resp := f.a.send(t, http.MethodPut, "/users/"+f.admin.ID.String(), `{"email":"new@example.com"}`,
			map[string]string{"X-Test-Acting-User": f.admin.ID.String(), header: uuid.NewString()}, 20*time.Second)
		authRequireStatus(t, resp, status)
		if changed := f.a.store.user(f.admin.ID).Email == "new@example.com"; changed != (status == http.StatusOK) {
			t.Errorf("%s: changed = %t", header, changed)
		}
	}
}

// A directory's or provider's address is not Nexara's to change, and a service user has none.
func TestPrepareEmailChange_NotLocal(t *testing.T) {
	t.Parallel()
	h := &UserHandler{}
	for source, want := range map[string]error{"oidc": errEmailNotLocal, authSourceService: errServiceUser} {
		_, err := h.prepareEmailChange(nil, db.User{AuthSource: source, Email: "a", CreatedAt: time.Now()}, "b@example.com")
		if !errors.Is(err, want) {
			t.Errorf("%s: err = %v, want %v", source, err, want)
		}
	}
}
