package handlers

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/auth"
	"github.com/bigjakk/nexara/internal/crypto"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

const (
	setupToken     = "token-of-an-invited-person-0123456789abcdefghi"
	setupPassword  = "Fresh-Passw0rd!x"
	linkExpiredMsg = "This link has expired or was already used."
)

func pendingUser(email string) db.User {
	return db.User{ID: uuid.New(), Email: email, IsActive: true, Role: "user", AuthSource: "local"}
}

func setupBody(token, password string) string {
	return `{"token":"` + token + `","password":"` + password + `"}`
}

// The set-password link is spent once, sets the password in the same step, and every bad
// link gets the same 410; a weak password or a changed account leaves the link unspent.
func TestPasswordSetup(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		prepare   func(s *epochStore, id uuid.UUID)
		password  string
		want      int
		wantError string
		spent     bool
		wantHash  string // "given": the password sent; "": none
	}{
		{"a live link", nil, setupPassword, http.StatusNoContent, "", true, "given"},
		{"a used link", func(s *epochStore, _ uuid.UUID) { s.portal.tokens[auth.HashToken(setupToken)].used = true }, setupPassword, http.StatusGone, "link_expired", true, ""},
		{"an expired link", func(s *epochStore, _ uuid.UUID) {
			s.portal.tokens[auth.HashToken(setupToken)].expires = time.Now().Add(-time.Minute)
		}, setupPassword, http.StatusGone, "link_expired", false, ""},
		{"a weak password keeps the link", nil, "weak", http.StatusUnprocessableEntity, "weak_password", false, ""},
		{"an account that has a password since", func(s *epochStore, id uuid.UUID) {
			s.after["CheckAccountSetupToken"] = func(s *epochStore) { s.users[id].PasswordHash = "x" }
		}, setupPassword, http.StatusGone, "link_expired", false, "x"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			u := pendingUser("invited@example.com")
			store := newEpochStore(u)
			store.addSetupToken(auth.HashToken(setupToken), u.ID, time.Now().Add(time.Hour))
			if tc.prepare != nil {
				tc.prepare(store, u.ID)
			}
			a := newEpochApp(t, store, epochOptions{})
			resp := a.post(t, "/auth/password-setup", setupBody(setupToken, tc.password))
			if resp.StatusCode != tc.want {
				t.Fatalf("status = %d, want %d", resp.StatusCode, tc.want)
			}
			if tc.want != http.StatusNoContent {
				if body := decodeObject(t, resp); body["error"] != tc.wantError {
					t.Errorf("error = %v, want %s", body["error"], tc.wantError)
				} else if tc.want == http.StatusGone && messageOf(body) != linkExpiredMsg {
					t.Errorf("message = %q, want the fixed one", messageOf(body))
				}
			}
			switch got := store.user(u.ID).PasswordHash; {
			case tc.wantHash == "given" && auth.CheckPassword(got, setupPassword) != nil,
				tc.wantHash != "given" && got != tc.wantHash:
				t.Errorf("stored hash = %q, want %q", got, tc.wantHash)
			}
			// The spend is rolled back with the password when the compare-and-set loses.
			if got := store.tokenUsed(auth.HashToken(setupToken)); tc.name != "a used link" && got != tc.spent {
				t.Errorf("link spent = %v, want %v", got, tc.spent)
			}
			if cookies := refreshCookies(resp); len(cookies) != 0 {
				t.Errorf("a session cookie was issued: %+v", cookies)
			}
			// Nothing the person sent reaches an audit row.
			for i, d := range store.auditDetailsWritten() {
				if strings.Contains(d, setupToken) || strings.Contains(d, setupPassword) {
					t.Errorf("audit row %s holds the token or the password: %s", store.auditActions()[i], d)
				}
			}
		})
	}
}

// Check reads the address without spending, and answers the one 410 for an unknown link.
func TestPasswordSetupCheck(t *testing.T) {
	t.Parallel()
	u := pendingUser("invited@example.com")
	store := newEpochStore(u)
	store.addSetupToken(auth.HashToken(setupToken), u.ID, time.Now().Add(time.Hour))
	a := newEpochApp(t, store, epochOptions{})
	for range 2 {
		resp := a.post(t, "/auth/password-setup/check", `{"token":"`+setupToken+`"}`)
		if body := decodeObject(t, resp); resp.StatusCode != http.StatusOK || body["email"] != u.Email {
			t.Fatalf("check = %d %v, want 200 and the address, every time", resp.StatusCode, body)
		}
	}
	if store.tokenUsed(auth.HashToken(setupToken)) {
		t.Error("check spent the link")
	}
	resp := a.post(t, "/auth/password-setup/check", `{"token":"another-token"}`)
	if body := decodeObject(t, resp); resp.StatusCode != http.StatusGone || messageOf(body) != linkExpiredMsg {
		t.Errorf("unknown link = %d %v, want the fixed 410", resp.StatusCode, body)
	}
}

// Two requests presenting one link: one sets the password, the other is told it was used.
func TestPasswordSetupRace(t *testing.T) {
	t.Parallel()
	u := pendingUser("invited@example.com")
	store := newEpochStore(u)
	store.addSetupToken(auth.HashToken(setupToken), u.ID, time.Now().Add(time.Hour))
	a := newEpochApp(t, store, epochOptions{})
	codes := make(chan int, 2)
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes <- a.post(t, "/auth/password-setup", setupBody(setupToken, setupPassword)).StatusCode
		}()
	}
	wg.Wait()
	close(codes)
	got := map[int]int{}
	for c := range codes {
		got[c]++
	}
	if got[http.StatusNoContent] != 1 || got[http.StatusGone] != 1 {
		t.Errorf("answers %v, want exactly one 204 and one 410", got)
	}
}

// A pending account is refused like an unknown address: the same 401 and reason class.
func TestLoginRefusesAPendingAccountLikeAnUnknownOne(t *testing.T) {
	t.Parallel()
	u := pendingUser("invited@example.com")
	a := newEpochApp(t, newEpochStore(u), epochOptions{})
	a.auth.SetPasswordLockoutStore(a.rdb)
	ran := 0
	a.auth.dummyBcrypt = func(string) { ran++ }
	resp, body := a.loginAs(t, u.Email, true)
	if ran != 1 {
		t.Errorf("the pending account ran the dummy bcrypt %d times, want once", ran)
	}
	_, unknownBody := a.loginAs(t, "nobody@example.com", true)
	if resp.StatusCode != http.StatusUnauthorized || messageOf(body) != messageOf(unknownBody) {
		t.Errorf("pending account = %d %q, want the unknown address's 401 %q", resp.StatusCode, messageOf(body), messageOf(unknownBody))
	}
	if rows, _ := auditOf(a, "login_failed_unknown_account"); len(rows) != 1 {
		t.Errorf("login_failed_unknown_account rows = %d, want 1 (the pending one); audit %v", len(rows), a.store.auditActions())
	}
	if rows, _ := auditOf(a, "login_failed"); len(rows) != 0 {
		t.Errorf("the pending account was recorded as a failure of its own: %+v", rows)
	}
}

func TestPortalSettings(t *testing.T) {
	t.Parallel()
	chanID, offID, smsID := uuid.New(), uuid.New(), uuid.New()
	newApp := func(t *testing.T) *epochApp {
		store := newEpochStore()
		store.putChannel(chanID, db.NotificationChannel{Enabled: true, ChannelType: "email"})
		store.putChannel(offID, db.NotificationChannel{Enabled: false, ChannelType: "email"})
		store.putChannel(smsID, db.NotificationChannel{Enabled: true, ChannelType: "slack"})
		return newEpochApp(t, store, epochOptions{})
	}
	put := func(a *epochApp, body string) (int, map[string]any) {
		resp := a.send(t, http.MethodPut, "/portal-admin/settings", body, map[string]string{"X-Test-Acting-User": uuid.NewString()}, 20*time.Second)
		return resp.StatusCode, decodeObject(t, resp)
	}

	t.Run("an invalid field changes nothing and is named", func(t *testing.T) {
		t.Parallel()
		a := newApp(t)
		for body, field := range map[string]string{
			`{"public_url":"ftp://example.com"}`:                   "public_url",
			`{"public_url":"https://u:p@example.com"}`:             "public_url",
			`{"mail_channel_id":"` + offID.String() + `"}`:         "mail_channel_id",
			`{"mail_channel_id":"` + smsID.String() + `"}`:         "mail_channel_id",
			`{"mail_channel_id":"` + uuid.NewString() + `"}`:       "mail_channel_id",
			`{"defaults":{"snapshot_limit":101}}`:                  "defaults.snapshot_limit",
			`{"defaults":{"people_limit":21}}`:                     "defaults.people_limit",
			`{"defaults":{"invite_days":0}}`:                       "defaults.invite_days",
			`{"defaults":{"colour":1}}`:                            "defaults.colour",
			`{"enabled":true,"defaults":{"memory_snapshots":"x"}}`: "defaults.memory_snapshots",
		} {
			status, resp := put(a, body)
			details, _ := resp["details"].(map[string]any)
			if status != http.StatusUnprocessableEntity || details[field] == nil {
				t.Errorf("%s = %d %v, want 422 naming %s", body, status, resp, field)
			}
		}
		if _, ok := a.store.setting("portal.enabled"); ok || len(a.store.auditActions()) != 0 {
			t.Errorf("a refused update wrote a setting or an audit row: %v", a.store.auditActions())
		}
	})

	t.Run("a plain-http address needs the confirmation", func(t *testing.T) {
		t.Parallel()
		a := newApp(t)
		status, resp := put(a, `{"public_url":"http://portal.example.com"}`)
		if status != http.StatusUnprocessableEntity || resp["error"] != "insecure_url_confirmation_required" {
			t.Fatalf("without it = %d %v, want 422 insecure_url_confirmation_required", status, resp)
		}
		if _, ok := a.store.setting("portal.public_url"); ok {
			t.Error("the address was stored before the confirmation")
		}
		if status, resp := put(a, `{"public_url":"http://portal.example.com","allow_insecure_url":true}`); status != http.StatusOK || resp["public_url"] != "http://portal.example.com" {
			t.Errorf("confirmed = %d %v, want 200 and the address", status, resp)
		}
		if _, details := auditOf(a, "portal_settings_update"); len(details) != 1 || !strings.Contains(details[0], `"allow_insecure_url":true`) {
			t.Errorf("audit details = %v, want the confirmation recorded", details)
		}
		// The stored address is not asked about again, with or without the flag.
		if status, resp := put(a, `{"public_url":"http://portal.example.com","enabled":true}`); status != http.StatusOK {
			t.Errorf("the stored address again = %d %v, want 200", status, resp)
		}
		if status, resp := put(a, `{"public_url":"http://other.example.com"}`); status != http.StatusUnprocessableEntity {
			t.Errorf("a different http address = %d %v, want 422", status, resp)
		}
	})

	t.Run("a channel edited since the page showed it is refused", func(t *testing.T) {
		t.Parallel()
		a := newApp(t)
		seen := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
		a.store.putChannel(chanID, db.NotificationChannel{Enabled: true, ChannelType: "email", UpdatedAt: seen})
		stale := `{"mail_channel_id":"` + chanID.String() + `","mail_channel_updated_at":"2026-01-01T00:00:00Z"}`
		if status, resp := put(a, stale); status != http.StatusConflict || resp["error"] != "channel_changed" {
			t.Errorf("a stale channel = %d %v, want 409 channel_changed", status, resp)
		}
		if _, ok := a.store.setting("portal.mail_channel_id"); ok {
			t.Error("the channel was stored")
		}
		fresh := `{"mail_channel_id":"` + chanID.String() + `","mail_channel_updated_at":"` + seen.Format(time.RFC3339Nano) + `"}`
		if status, resp := put(a, fresh); status != http.StatusOK {
			t.Errorf("the channel as shown = %d %v, want 200", status, resp)
		}
	})

	t.Run("a subset is written, merged, normalized and audited", func(t *testing.T) {
		t.Parallel()
		a := newApp(t)
		status, resp := put(a, `{"enabled":true,"public_url":"https://portal.example.com/","mail_channel_id":"`+chanID.String()+`","defaults":{"invite_days":14}}`)
		ready, _ := resp["ready"].(map[string]any)
		defaults, _ := resp["defaults"].(map[string]any)
		if status != http.StatusOK || resp["enabled"] != true || resp["public_url"] != "https://portal.example.com" ||
			resp["mail_channel_id"] != chanID.String() || ready["public_url"] != true || ready["mail"] != true ||
			defaults["invite_days"] != float64(14) || defaults["snapshot_limit"] != float64(3) || defaults["people_limit"] != float64(5) {
			t.Fatalf("PUT = %d %v", status, resp)
		}
		if got, _ := a.store.setting("portal.public_url"); string(got) != `"https://portal.example.com"` {
			t.Errorf("stored public_url = %s", got)
		}
		if actions := a.store.auditActions(); len(actions) != 1 || actions[0] != "portal_settings_update" {
			t.Errorf("audit rows = %v, want one portal_settings_update", actions)
		}
		// The channel is cleared by an empty string and by null alike.
		for _, body := range []string{`{"mail_channel_id":""}`, `{"mail_channel_id":"` + chanID.String() + `"}`, `{"mail_channel_id":null}`} {
			if status, resp := put(a, body); status != http.StatusOK {
				t.Fatalf("PUT %s = %d %v", body, status, resp)
			}
			if got, _ := a.store.setting("portal.mail_channel_id"); strings.Contains(body, chanID.String()) != (string(got) != "null") {
				t.Errorf("after %s the stored channel is %s", body, got)
			}
		}
	})

	t.Run("the test email goes to the caller only, and says nothing of a failure", func(t *testing.T) {
		t.Parallel()
		a := newApp(t)
		caller := pendingUser("staff@example.com")
		caller.PasswordHash = "x"
		a.store.users[caller.ID] = &caller
		as := map[string]string{"X-Test-Acting-User": caller.ID.String()}
		send := func() (int, map[string]any) {
			resp := a.send(t, http.MethodPost, "/portal-admin/settings/test-mail", "", as, 20*time.Second)
			return resp.StatusCode, decodeObject(t, resp)
		}
		if status, body := send(); status != http.StatusConflict || body["error"] != "invites_not_set_up" {
			t.Errorf("without a channel = %d %v, want 409 invites_not_set_up", status, body)
		}
		put(a, `{"mail_channel_id":"`+chanID.String()+`"}`)
		if status, body := send(); status != http.StatusOK || body["sent"] != true || len(a.mail.to) != 1 || a.mail.to[0] != caller.Email {
			t.Errorf("with a channel = %d %v to %v, want 200 sent to the caller", status, body, a.mail.to)
		}
		a.mail.err = errTestSMTP
		status, body := send()
		if status != http.StatusBadGateway || body["error"] != "send_failed" || messageOf(body) != portalTestMailFailed || strings.Contains(messageOf(body), errTestSMTP.Error()) {
			t.Errorf("a failing server = %d %v, want 502 with the fixed message", status, body)
		}
	})
}

// A role for a portal customer needs the acknowledgement; one who already has a role, or no
// machines, does not.
func TestAssignRoleAcknowledgesAPortalAccount(t *testing.T) {
	t.Parallel()
	roleID := uuid.New().String()
	tests := []struct {
		name     string
		machines int64
		hasRole  bool
		body     string
		want     int
	}{
		{"a customer, not acknowledged", 2, false, "", http.StatusUnprocessableEntity},
		{"a customer, acknowledged", 2, false, `,"acknowledge_portal_account":true`, http.StatusCreated},
		{"a customer who has a role already", 2, true, "", http.StatusCreated},
		{"an account with no machines", 0, false, "", http.StatusCreated},
		{"a customer whose legacy role column says admin", 2, false, "", http.StatusUnprocessableEntity},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			u := pendingUser("customer@example.com")
			if strings.Contains(tc.name, "legacy") {
				u.Role = "admin"
			}
			store := newEpochStore(u)
			store.portal.machines = map[uuid.UUID]int64{u.ID: tc.machines}
			if tc.hasRole {
				store.userRoles = map[uuid.UUID][]db.ListUserRolesRow{u.ID: {{}}}
			}
			a := newEpochApp(t, store, epochOptions{})
			resp := a.post(t, "/rbac/users/"+u.ID.String()+"/roles", `{"role_id":"`+roleID+`"`+tc.body+`}`)
			body := decodeObject(t, resp)
			if resp.StatusCode != tc.want {
				t.Fatalf("status = %d %v, want %d", resp.StatusCode, body, tc.want)
			}
			if tc.want == http.StatusUnprocessableEntity {
				details, _ := body["details"].(map[string]any)
				if body["error"] != "portal_account_ack_required" || details["portal_machines"] != float64(2) ||
					details["acknowledge_field"] != "acknowledge_portal_account" {
					t.Errorf("refusal = %v, want the code, the machine count and the field to resend", body)
				}
				if len(store.named("AssignUserRole")) != 0 {
					t.Error("the role was assigned although the gate refused")
				}
			}
		})
	}
}

// Deleting an account that owns a portal machine is a 409, not a 500; any other failure stays one.
func TestDeleteUserThatOwnsMachines(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		err  error
		want int
	}{
		"the owner check":    {&pgconn.PgError{Code: "23514", ConstraintName: "portal_machines_owner_or_detached"}, http.StatusConflict},
		"another check":      {&pgconn.PgError{Code: "23514", ConstraintName: "something_else"}, http.StatusInternalServerError},
		"a plain failure":    {errRaceBug, http.StatusInternalServerError},
		"nothing in the way": {nil, http.StatusNoContent},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			u, admin := pendingUser("owner@example.com"), epochUser(t, epochAdminEmail, 0)
			store := newEpochStore(u, admin)
			if tc.err != nil {
				store.failOn["DeleteUser"] = tc.err
			}
			a := newEpochApp(t, store, epochOptions{})
			resp := a.send(t, http.MethodDelete, "/users/"+u.ID.String(), "", map[string]string{"X-Test-Acting-User": admin.ID.String()}, 20*time.Second)
			if resp.StatusCode != tc.want {
				t.Errorf("status = %d, want %d", resp.StatusCode, tc.want)
			}
			if tc.want == http.StatusConflict {
				if msg := messageOf(decodeObject(t, resp)); !strings.Contains(msg, "owns machines") {
					t.Errorf("message = %q", msg)
				}
			}
		})
	}
}

// Changing or deleting the channel the portal mails through also needs manage:portal.
func TestPortalMailChannelNeedsManagePortal(t *testing.T) {
	t.Parallel()
	portalChan, otherChan := uuid.New(), uuid.New()
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		for _, tc := range []struct {
			name, role string
			channel    uuid.UUID
			want       int
		}{
			{"the portal's channel, without manage:portal", "viewer", portalChan, http.StatusForbidden},
			{"another channel, without manage:portal", "viewer", otherChan, http.StatusNoContent},
			{"the portal's channel, with manage:portal", "admin", portalChan, http.StatusNoContent},
		} {
			if method == http.MethodPut && tc.want == http.StatusNoContent {
				continue // the update's own body is not this test's subject
			}
			t.Run(method+" "+tc.name, func(t *testing.T) {
				t.Parallel()
				store := newEpochStore()
				store.putChannel(portalChan, db.NotificationChannel{Enabled: true, ChannelType: "email"})
				store.putChannel(otherChan, db.NotificationChannel{Enabled: true, ChannelType: "email"})
				store.putSetting("portal.mail_channel_id", `"`+portalChan.String()+`"`)
				a := newEpochApp(t, store, epochOptions{})
				resp := a.send(t, method, "/notification-channels/"+tc.channel.String(), "{}",
					map[string]string{"X-Test-Acting-User": uuid.NewString(), "X-Test-Acting-Role": tc.role}, 20*time.Second)
				if resp.StatusCode != tc.want {
					t.Errorf("status = %d, want %d", resp.StatusCode, tc.want)
				}
			})
		}
	}
}

// The portal guard of a channel change runs after the row is locked FOR UPDATE, inside the write's
// transaction (it reads the portal's channel setting there), and a settings save that picks a channel
// reads it FOR SHARE in its own: either order of the two ends with the guard seeing the other's result.
func TestPortalChannelGuardRunsUnderTheRowLock(t *testing.T) {
	t.Parallel()
	chanID := uuid.New()
	for _, tc := range []struct {
		name, method, path, body string
		lock, write              string
		guarded                  bool // the portal guard reads the channel setting between the two
	}{
		{"delete", http.MethodDelete, "/notification-channels/" + chanID.String(), "{}", "GetNotificationChannelForUpdate", "DeleteNotificationChannel", true},
		{"update", http.MethodPut, "/notification-channels/" + chanID.String(), `{"name":"renamed"}`, "GetNotificationChannelForUpdate", "UpdateNotificationChannel", true},
		{"settings", http.MethodPut, "/portal-admin/settings", `{"mail_channel_id":"` + chanID.String() + `"}`, "GetNotificationChannelForShare", "UpsertSetting", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := newEpochStore()
			store.putChannel(chanID, db.NotificationChannel{Enabled: true, ChannelType: "email"})
			a := newEpochApp(t, store, epochOptions{})
			resp := a.send(t, tc.method, tc.path, tc.body,
				map[string]string{"X-Test-Acting-User": uuid.NewString(), "X-Test-Acting-Role": "admin"}, 20*time.Second)
			if resp.StatusCode >= 300 {
				t.Fatalf("status = %d", resp.StatusCode)
			}
			lock, guard, write := -1, -1, -1
			for i, st := range a.store.statements() {
				switch {
				case st.name == tc.lock:
					lock = i
				case st.name == tc.write:
					write = i
				case st.name == "GetSetting" && st.args[0] == "portal.mail_channel_id" && st.inTx:
					guard = i
				}
				if (st.name == tc.lock || st.name == tc.write) && !st.inTx {
					t.Errorf("%s ran outside a transaction", st.name)
				}
			}
			if lock < 0 || write < 0 || lock > write {
				t.Errorf("%s at %d, %s at %d: the row must be locked before the write", tc.lock, lock, tc.write, write)
			}
			if tc.guarded && (guard < lock || guard > write) {
				t.Errorf("the guard's read of the channel setting is at %d, want inside the transaction between %d and %d", guard, lock, write)
			}
		})
	}
}

// The channel list's host and sender go to callers who manage channels or the portal, not to a
// holder of view:notification_channel alone.
func TestChannelListSummaryIsGated(t *testing.T) {
	t.Parallel()
	enc, err := crypto.Encrypt(`{"host":"smtp.example.com","from":"nexara@example.com"}`, testEncryptionKey)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		perms []auth.ScopedPermission
		want  bool
	}{
		{"view only", []auth.ScopedPermission{{Action: "view", Resource: "notification_channel", ScopeType: "global"}}, false},
		{"manage channels", []auth.ScopedPermission{{Action: "manage", Resource: "notification_channel", ScopeType: "global"}}, true},
		{"manage the portal", []auth.ScopedPermission{{Action: "manage", Resource: "portal", ScopeType: "global"}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dbtx := &auditRowsDBTX{rowsFor: map[string][]any{"ListNotificationChannels": {db.NotificationChannel{ID: uuid.New(), ChannelType: "email", ConfigEncrypted: enc}}}}
			h := NewAlertHandler(db.New(dbtx), testEncryptionKey, nil, nil)
			app := fiber.New()
			app.Use(func(c fiber.Ctx) error {
				c.Locals("user_id", uuid.New())
				c.Locals("rbac_engine", &permsEngine{perms: tc.perms})
				return c.Next()
			})
			app.Get("/c", withRequestParams(t, apischema.Properties{}, nil, h.ListChannels))
			resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/c", nil))
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if got := strings.Contains(string(raw), "smtp.example.com"); got != tc.want {
				t.Errorf("summary present = %v, want %v: %s", got, tc.want, raw)
			}
		})
	}
}
