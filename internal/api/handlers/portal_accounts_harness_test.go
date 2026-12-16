package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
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
	expires time.Time
	used    bool
}

// portalFakeState is guarded by the store's lock.
type portalFakeState struct {
	settings map[string]json.RawMessage // global rows, by key
	channels map[uuid.UUID]db.NotificationChannel
	tokens   map[string]*fakeSetupToken // by token hash
	machines map[uuid.UUID]int64        // active machines of an account
}

func (s *epochStore) addSetupToken(hash string, user uuid.UUID, expires time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.portal.tokens == nil {
		s.portal.tokens = map[string]*fakeSetupToken{}
	}
	s.portal.tokens[hash] = &fakeSetupToken{user: user, expires: expires}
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

func (s *epochStore) portalExec(name string, args []any, remember func(func())) (pgconn.CommandTag, bool) {
	switch name {
	case "SetInvitedAccountPassword": // password_hash, id
		u, ok := s.users[args[1].(uuid.UUID)]
		if !ok || !pending(u) || !u.IsActive {
			return pgconn.NewCommandTag("UPDATE 0"), true
		}
		before := *u
		remember(func() { *u = before })
		u.PasswordHash = args[0].(string)
		return pgconn.NewCommandTag("UPDATE 1"), true
	case "DeleteNotificationChannel":
		return pgconn.NewCommandTag("DELETE 1"), true
	case "DeleteUser":
		delete(s.users, args[0].(uuid.UUID))
		return pgconn.NewCommandTag("DELETE 1"), true
	}
	return pgconn.CommandTag{}, false
}

func (s *epochStore) portalQueryRow(name string, args []any, remember func(func())) (pgx.Row, bool) {
	switch name {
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
		t := s.portal.tokens[args[0].(string)]
		if t == nil || t.used || !t.expires.After(time.Now()) {
			return authFakeRow{err: pgx.ErrNoRows}, true
		}
		if u := s.users[t.user]; u != nil && pending(u) && u.IsActive {
			return authFakeScalar{value: u.Email}, true
		}
		return authFakeRow{err: pgx.ErrNoRows}, true
	case "SpendAccountSetupToken": // token_hash
		t := s.portal.tokens[args[0].(string)]
		if t == nil || t.used || !t.expires.After(time.Now()) {
			return authFakeRow{err: pgx.ErrNoRows}, true
		}
		remember(func() { t.used = false })
		t.used = true
		return authFakeScalar{value: t.user}, true
	case "CountPortalMachinesForUser":
		return authFakeScalar{value: s.portal.machines[args[0].(uuid.UUID)]}, true
	case "CountUserRoleAssignments":
		return authFakeScalar{value: int64(len(s.userRoles[args[0].(uuid.UUID)]))}, true
	}
	return nil, false
}

// fakeMailer records what the portal would send; err fails the send.
type fakeMailer struct {
	mu   sync.Mutex
	to   []string
	msgs []portal.Message
	err  error
}

func (m *fakeMailer) Send(_ context.Context, to string, msg portal.Message) error {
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
	app.Get("/portal-admin/settings", withRequestParams(t, apischema.Properties{}, nil, a.portalAdmin.GetSettings))
	app.Put("/portal-admin/settings", withRequestParams(t, apischema.Properties{
		"enabled":         {Type: apischema.Boolean, Optional: true},
		"public_url":      {Type: apischema.String, Optional: true, MaxLength: apischema.Ptr(2048)},
		"mail_channel_id": {Type: apischema.String, Optional: true, Pattern: apischema.Rule("uuid-or-empty")},
		"defaults":        {Type: apischema.Object, Optional: true},

		"mail_channel_updated_at": {Type: apischema.String, Optional: true},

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
	app.Post("/rbac/users/:user_id/roles", withRequestParams(t, apischema.Properties{
		"user_id":                    {Type: apischema.String, Format: "uuid", Source: apischema.SourcePath},
		"role_id":                    {Type: apischema.String, Format: "uuid"},
		"scope_type":                 {Type: apischema.String, Optional: true, Default: "global", Enum: []string{"global", "cluster"}},
		"scope_id":                   {Type: apischema.String, Optional: true, Format: "uuid"},
		"acknowledge_portal_account": {Type: apischema.Boolean, Optional: true, Default: false},
	}, []string{"user_id"}, rbacH.AssignUserRole))
	app.Delete("/users/:id", withRequestParams(t, apischema.Properties{
		"id": {Type: apischema.String, Format: "uuid", Source: apischema.SourcePath}}, []string{"id"}, a.users.Delete))
}

var errTestSMTP = errors.New("535 authentication failed for mailer@mail.example.com")
