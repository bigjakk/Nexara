package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/redis/go-redis/v9"

	"testing"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/auth"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/portal"
)

// The portal's account and settings statements, for the epochStore: the predicates are
// the SQL's (queries/portal_accounts.sql), which internal/db pins against Postgres.

type fakeSetupToken struct {
	user    uuid.UUID
	purpose string // "invite" or "reset"
	epoch   int64  // a reset link's: the account's auth epoch when it was issued
	expires time.Time
	used    bool
}

// portalFakeState is guarded by the store's lock.
type portalFakeState struct {
	settings map[string]json.RawMessage // global rows, by key
	channels map[uuid.UUID]db.NotificationChannel
	tokens   map[string]*fakeSetupToken // by token hash
	machines map[uuid.UUID]int64        // active machines of an account
	owned    []*fakeOwnedMachine        // portal_machines rows, for the delete of their owner
	places   []*fakePlace               // portal_machine_users rows on active machines, for the delete of a member
}

// fakePlace is an account's place on someone else's active machine.
type fakePlace struct {
	row     db.RemovePortalMembershipsOfRow
	user    uuid.UUID
	removed bool
}

// placeOn puts the account on a new active machine of someone else's.
func (s *epochStore) placeOn(user, cluster uuid.UUID, vmid int32) {
	s.mu.Lock()
	defer s.mu.Unlock()
	row := db.RemovePortalMembershipsOfRow{MachineID: uuid.New(), ClusterID: cluster, Vmid: vmid}
	s.portal.places = append(s.portal.places, &fakePlace{row: row, user: user})
}

// placesOf counts the account's places that are still there.
func (s *epochStore) placesOf(user uuid.UUID) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, p := range s.portal.places {
		if p.user == user && !p.removed {
			n++
		}
	}
	return n
}

// fakeOwnedMachine is a portal_machines row as the delete of its owner reads it.
type fakeOwnedMachine struct {
	row      db.ListPortalMachinesOwnedByRow
	owner    uuid.UUID
	detached bool
}

// ownMachine gives the account a new active machine and returns its row.
func (s *epochStore) ownMachine(owner, cluster uuid.UUID, vmid int32, name string) db.ListPortalMachinesOwnedByRow {
	s.mu.Lock()
	defer s.mu.Unlock()
	row := db.ListPortalMachinesOwnedByRow{ID: uuid.New(), ClusterID: cluster, ClusterName: "cluster01", Vmid: vmid,
		GuestType: "qemu", GuestName: name, GuestRowType: pgtype.Text{String: "qemu", Valid: true}}
	s.portal.owned = append(s.portal.owned, &fakeOwnedMachine{row: row, owner: owner})
	return row
}

// activeMachinesOf are the ids of the account's machines that are not detached.
func (s *epochStore) activeMachinesOf(owner uuid.UUID) []uuid.UUID {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []uuid.UUID
	for _, m := range s.portal.owned {
		if m.owner == owner && !m.detached {
			out = append(out, m.row.ID)
		}
	}
	return out
}

func (s *epochStore) addSetupToken(hash string, user uuid.UUID, expires time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.portal.tokens == nil {
		s.portal.tokens = map[string]*fakeSetupToken{}
	}
	s.portal.tokens[hash] = &fakeSetupToken{user: user, purpose: "invite", expires: expires}
}

// addResetToken stores a password-reset link of the account, at its epoch now.
func (s *epochStore) addResetToken(hash string, user uuid.UUID, expires time.Time) {
	s.addSetupToken(hash, user, expires)
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.portal.tokens[hash]
	t.purpose, t.epoch = "reset", s.users[user].AuthEpoch
}

func (s *epochStore) tokenUsed(hash string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.portal.tokens[hash]
	return t != nil && t.used
}

func (s *epochStore) setting(key string) (json.RawMessage, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.portal.settings[key]
	return v, ok
}

func (s *epochStore) putSetting(key, value string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.portal.settings == nil {
		s.portal.settings = map[string]json.RawMessage{}
	}
	s.portal.settings[key] = json.RawMessage(value)
}

func (s *epochStore) putChannel(id uuid.UUID, ch db.NotificationChannel) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.portal.channels == nil {
		s.portal.channels = map[uuid.UUID]db.NotificationChannel{}
	}
	ch.ID = id
	s.portal.channels[id] = ch
}

// pending says whether an account is waiting for a first password, as CheckAccountSetupToken's join does.
func pending(u *db.User) bool { return u.PasswordHash == "" && u.AuthSource == "local" }

// holdsPlace: the account owns or is a person on an active machine, which a set-password link needs.
// Called with the store's lock held.
func (s *epochStore) holdsPlace(id uuid.UUID) bool {
	return s.portal.machines[id] > 0 ||
		slices.ContainsFunc(s.portal.owned, func(m *fakeOwnedMachine) bool { return m.owner == id && !m.detached }) ||
		slices.ContainsFunc(s.portal.places, func(p *fakePlace) bool { return p.user == id && !p.removed })
}

// customer: the account a reset link is for, with a password (queries/portal_accounts.sql).
// Called with the store's lock held.
func (s *epochStore) customer(u *db.User) bool {
	return u.PasswordHash != "" && u.AuthSource == "local" && u.IsActive && u.Role != "admin" &&
		u.ID != auth.SystemUserID && len(s.userRoles[u.ID]) == 0 && s.holdsPlace(u.ID)
}

// liveToken is the link the hash names while it is unused, unexpired and of the purpose.
func (s *epochStore) liveToken(hash, purpose string) *fakeSetupToken {
	t := s.portal.tokens[hash]
	if t == nil || t.purpose != purpose || t.used || !t.expires.After(time.Now()) {
		return nil
	}
	return t
}

func (s *epochStore) portalExec(name string, args []any, remember func(func())) (pgconn.CommandTag, bool, error) {
	switch name {
	case "SetPasswordFromResetLink": // password_hash, id, auth_epoch
		u, ok := s.users[args[1].(uuid.UUID)]
		if !ok || !s.customer(u) || u.AuthEpoch != args[2].(int64) {
			return pgconn.NewCommandTag("UPDATE 0"), true, nil
		}
		before := *u
		remember(func() { *u = before })
		u.PasswordHash = args[0].(string)
		return pgconn.NewCommandTag("UPDATE 1"), true, nil
	case "SupersedePendingSetupTokens": // user_id
		for _, tok := range s.portal.tokens {
			if tok.user == args[0].(uuid.UUID) && !tok.used {
				tok.used = true
				remember(func() { tok.used = false })
			}
		}
		return pgconn.NewCommandTag("UPDATE 1"), true, nil
	case "SetInvitedAccountPassword": // password_hash, id
		u, ok := s.users[args[1].(uuid.UUID)]
		if !ok || !pending(u) || !u.IsActive || !s.holdsPlace(u.ID) {
			return pgconn.NewCommandTag("UPDATE 0"), true, nil
		}
		before := *u
		remember(func() { *u = before })
		u.PasswordHash = args[0].(string)
		return pgconn.NewCommandTag("UPDATE 1"), true, nil
	case "DeleteNotificationChannel":
		return pgconn.NewCommandTag("DELETE 1"), true, nil
	case "SetLocalLockTimeout":
		return pgconn.NewCommandTag("SELECT 1"), true, nil
	case "DeleteUser":
		// ON DELETE SET NULL, then portal_machines_owner_or_detached on an active machine.
		id := args[0].(uuid.UUID)
		for _, m := range s.portal.owned {
			if m.owner == id && !m.detached {
				return pgconn.CommandTag{}, true, &pgconn.PgError{Code: "23514", ConstraintName: "portal_machines_owner_or_detached"}
			}
		}
		u, ok := s.users[id]
		if !ok {
			return pgconn.NewCommandTag("DELETE 0"), true, nil
		}
		remember(func() { s.users[id] = u })
		delete(s.users, id)
		return pgconn.NewCommandTag("DELETE 1"), true, nil
	}
	return pgconn.CommandTag{}, false, nil
}

// portalQuery answers the portal's :many statements of an account's delete, with the SQL's
// predicates: the owner's machines that are not detached, and the account's places on active ones.
func (s *epochStore) portalQuery(name string, args []any, remember func(func())) (pgx.Rows, bool) {
	switch name {
	case "ListPortalMachinesOwnedBy", "DetachPortalMachinesOwnedBy": // owner_id
		owner := uuid.UUID(args[0].(pgtype.UUID).Bytes)
		var items []any
		for _, m := range s.portal.owned {
			if m.owner != owner || m.detached {
				continue
			}
			if name == "ListPortalMachinesOwnedBy" {
				items = append(items, m.row)
				continue
			}
			remember(func() { m.detached = false })
			m.detached = true
			items = append(items, db.DetachPortalMachinesOwnedByRow{ID: m.row.ID, ClusterID: m.row.ClusterID, Vmid: m.row.Vmid})
		}
		return &authFakeRows{items: items}, true
	case "RemovePortalMembershipsOf": // user_id
		var items []any
		for _, p := range s.portal.places {
			if p.user != args[0].(uuid.UUID) || p.removed {
				continue
			}
			remember(func() { p.removed = false })
			p.removed = true
			items = append(items, p.row)
		}
		return &authFakeRows{items: items}, true
	}
	return nil, false
}

func (s *epochStore) portalQueryRow(name string, args []any, remember func(func())) (pgx.Row, bool) {
	switch name {
	case "AdoptPendingLocalAccount": // auth_source, oidc_issuer, oidc_subject, email: the address's only account, if pending
		var named []*db.User
		email := args[3].(string)
		for _, u := range s.users { // case ignored between ASCII addresses only, as the SQL does
			if u.Email == email || isASCII(u.Email) && isASCII(email) && strings.EqualFold(u.Email, email) {
				named = append(named, u)
			}
		}
		iss, sub := args[1].(string), args[2].(string)
		if len(named) != 1 || !pending(named[0]) || !named[0].IsActive || named[0].Role == "admin" ||
			args[0].(string) == "oidc" && (iss == "" || sub == "") {
			return authFakeRow{err: pgx.ErrNoRows}, true
		}
		u, before := named[0], *named[0]
		remember(func() { *u = before })
		u.AuthSource = args[0].(string)
		if iss != "" && sub != "" {
			u.OidcIssuer, u.OidcSubject = iss, sub
		}
		return authFakeRow{value: *u}, true
	case "GetSetting": // key, scope, scope_id
		if v, ok := s.portal.settings[args[0].(string)]; ok {
			return authFakeRow{value: db.Setting{Key: args[0].(string), Value: v, Scope: "global"}}, true
		}
		return authFakeRow{err: pgx.ErrNoRows}, true
	case "UpsertSetting": // key, value, scope, scope_id
		key := args[0].(string)
		if s.portal.settings == nil {
			s.portal.settings = map[string]json.RawMessage{}
		}
		was, had := s.portal.settings[key]
		remember(func() {
			if had {
				s.portal.settings[key] = was
			} else {
				delete(s.portal.settings, key)
			}
		})
		s.portal.settings[key] = args[1].(json.RawMessage)
		return authFakeRow{value: db.Setting{Key: key, Value: s.portal.settings[key], Scope: "global"}}, true
	case "GetNotificationChannel", "GetNotificationChannelForUpdate", "GetNotificationChannelForShare":
		if ch, ok := s.portal.channels[args[0].(uuid.UUID)]; ok {
			return authFakeRow{value: ch}, true
		}
		return authFakeRow{err: pgx.ErrNoRows}, true
	case "UpdateNotificationChannel":
		return authFakeRow{value: s.portal.channels[args[0].(uuid.UUID)]}, true
	case "CheckAccountSetupToken": // token_hash
		t := s.liveToken(args[0].(string), "invite")
		if t == nil {
			return authFakeRow{err: pgx.ErrNoRows}, true
		}
		if u := s.users[t.user]; u != nil && pending(u) && u.IsActive && s.holdsPlace(u.ID) {
			return authFakeScalar{value: u.Email}, true
		}
		return authFakeRow{err: pgx.ErrNoRows}, true
	case "CheckPasswordResetToken": // token_hash
		if t := s.liveToken(args[0].(string), "reset"); t != nil {
			if u := s.users[t.user]; u != nil && s.customer(u) && u.AuthEpoch == t.epoch {
				return authFakeScalar{value: u.Email}, true
			}
		}
		return authFakeRow{err: pgx.ErrNoRows}, true
	case "SpendAccountSetupToken", "SpendPasswordResetToken": // token_hash
		purpose := "invite"
		if name == "SpendPasswordResetToken" {
			purpose = "reset"
		}
		t := s.liveToken(args[0].(string), purpose)
		if t == nil {
			return authFakeRow{err: pgx.ErrNoRows}, true
		}
		remember(func() { t.used = false })
		t.used = true
		if purpose == "reset" {
			return authFakeRow{value: db.SpendPasswordResetTokenRow{UserID: t.user, AuthEpoch: t.epoch}}, true
		}
		return authFakeScalar{value: t.user}, true
	case "CountPortalMachinesForUser":
		return authFakeScalar{value: s.portal.machines[args[0].(uuid.UUID)]}, true
	case "CountUserRoleAssignments":
		return authFakeScalar{value: int64(len(s.userRoles[args[0].(uuid.UUID)]))}, true
	case "LockUserForDelete": // id
		if _, ok := s.users[args[0].(uuid.UUID)]; ok {
			return authFakeScalar{value: args[0].(uuid.UUID)}, true
		}
		return authFakeRow{err: pgx.ErrNoRows}, true
	}
	return nil, false
}

// fakeMailer records what the portal would send; err fails the send; onSend, when set, runs first.
type fakeMailer struct {
	mu     sync.Mutex
	to     []string
	msgs   []portal.Message
	err    error
	onSend func()
}

func (m *fakeMailer) Send(_ context.Context, to string, msg portal.Message) error {
	if m.onSend != nil {
		m.onSend()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return m.err
	}
	m.to, m.msgs = append(m.to, to), append(m.msgs, msg)
	return nil
}

// mountPortalAccounts adds the portal's account and settings routes to the harness app,
// each behind the mirror of its declaration (internal/api/registry_portal_admin.go,
// registry_auth.go, registry_rbac.go).
func (a *epochApp) mountPortalAccounts(t *testing.T, app *fiber.App, rdb *redis.Client) {
	t.Helper()
	queries := db.New(authFakeConn{store: &a.store.authFakeDB})
	a.mail = &fakeMailer{}
	a.portalAdmin = &PortalAdminHandler{pool: a.pool, queries: queries, mailer: a.mail}
	a.setup = &PasswordSetupHandler{pool: a.pool, queries: queries}
	rbacH := &RBACHandler{queries: queries, rbac: auth.NewRBACEngine(queries, rdb)}

	token := apischema.Property{Type: apischema.String, MinLength: apischema.Ptr(1), MaxLength: apischema.Ptr(256)}
	app.Post("/auth/password-setup/check", withRequestParams(t, apischema.Properties{"token": token}, nil, a.setup.Check))
	app.Post("/auth/password-setup", withRequestParams(t, apischema.Properties{
		"token": token, "password": {Type: apischema.String, MinLength: apischema.Ptr(1), MaxLength: apischema.Ptr(1024)},
	}, nil, a.setup.Setup))
	app.Post("/auth/password-reset/check", withRequestParams(t, apischema.Properties{"token": token}, nil, a.setup.CheckReset))
	app.Post("/auth/password-reset/request", withRequestParams(t, apischema.Properties{
		"email": {Type: apischema.String, MinLength: apischema.Ptr(1), MaxLength: apischema.Ptr(320)},
	}, nil, a.setup.RequestReset))
	app.Post("/auth/password-reset", withRequestParams(t, apischema.Properties{
		"token": token, "password": {Type: apischema.String, MinLength: apischema.Ptr(1), MaxLength: apischema.Ptr(1024)},
	}, nil, a.setup.Reset))
	app.Get("/portal-admin/settings", withRequestParams(t, apischema.Properties{}, nil, a.portalAdmin.GetSettings))
	app.Put("/portal-admin/settings", withRequestParams(t, apischema.Properties{
		"enabled":         {Type: apischema.Boolean, Optional: true},
		"public_url":      {Type: apischema.String, Optional: true, MaxLength: apischema.Ptr(2048)},
		"mail_channel_id": {Type: apischema.String, Optional: true, Pattern: apischema.Rule("uuid-or-empty")},
		"defaults":        {Type: apischema.Object, Optional: true},

		"mail_channel_updated_at": {Type: apischema.String, Optional: true},

		"staff_channel_id":         {Type: apischema.String, Optional: true, Pattern: apischema.Rule("uuid-or-empty")},
		"staff_channel_updated_at": {Type: apischema.String, Optional: true},

		"allow_insecure_url": {Type: apischema.Boolean, Optional: true, Default: false},
	}, nil, a.portalAdmin.UpdateSettings))
	alerts := &AlertHandler{queries: queries, pool: a.pool}
	chanParam := apischema.Properties{"id": {Type: apischema.String, Format: "uuid", Source: apischema.SourcePath}}
	updateParam := apischema.Properties{"id": chanParam["id"], "name": {Type: apischema.String, Optional: true},
		"channel_type": {Type: apischema.String, Optional: true}, "config": {Type: apischema.Object, Optional: true},
		"enabled": {Type: apischema.Boolean, Optional: true}, "allow_private_address": {Type: apischema.Boolean, Optional: true}}
	app.Put("/notification-channels/:id", withRequestParams(t, updateParam, []string{"id"}, alerts.UpdateChannel))
	app.Delete("/notification-channels/:id", withRequestParams(t, chanParam, []string{"id"}, alerts.DeleteChannel))
	app.Post("/portal-admin/settings/test-mail", withRequestParams(t, apischema.Properties{}, nil, a.portalAdmin.TestMail))
	app.Post("/portal-admin/settings/test-notice", withRequestParams(t, apischema.Properties{}, nil, a.portalAdmin.TestNotice))
	app.Post("/rbac/users/:user_id/roles", withRequestParams(t, apischema.Properties{
		"user_id":                    {Type: apischema.String, Format: "uuid", Source: apischema.SourcePath},
		"role_id":                    {Type: apischema.String, Format: "uuid"},
		"scope_type":                 {Type: apischema.String, Optional: true, Default: "global", Enum: []string{"global", "cluster"}},
		"scope_id":                   {Type: apischema.String, Optional: true, Format: "uuid"},
		"acknowledge_portal_account": {Type: apischema.Boolean, Optional: true, Default: false},
	}, []string{"user_id"}, rbacH.AssignUserRole))
	app.Delete("/users/:id", withRequestParams(t, apischema.Properties{
		"id":              {Type: apischema.String, Format: "uuid", Source: apischema.SourcePath},
		"detach_machines": {Type: apischema.String, Optional: true, MaxLength: apischema.Ptr(64)},
	}, []string{"id"}, a.users.Delete))
}

var errTestSMTP = errors.New("535 authentication failed for mailer@mail.example.com")

func isASCII(s string) bool {
	for i := range len(s) {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}
