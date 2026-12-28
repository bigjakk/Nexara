package handlers

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/auth"
	"github.com/bigjakk/nexara/internal/crypto"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/notifications"
	"github.com/bigjakk/nexara/internal/portal"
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
			store.placeOn(u.ID, uuid.New(), 100) // a link works only while its account is on a machine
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
	store.placeOn(u.ID, uuid.New(), 100)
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
	store.placeOn(u.ID, uuid.New(), 100)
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

// A reset link sets the password of a customer account once and ends its sessions; any
// other link, one older than the account's last credential change, or an account no longer
// a customer one gets the set-password 410 and keeps its password and sessions. The check
// answers as the reset would, spending nothing. (The rule itself: TestPasswordResetQueries.)
func TestPasswordReset(t *testing.T) {
	t.Parallel()
	const resetToken = "token-of-a-password-reset-0123456789abcdefghi"
	tests := []struct {
		name     string
		prepare  func(s *epochStore, id uuid.UUID)
		password string
		check    int // the check's answer, before the reset; 0: not asked
		want     int
	}{
		{"a live link", nil, setupPassword, http.StatusOK, http.StatusNoContent},
		{"a weak password keeps the link", nil, "weak", http.StatusOK, http.StatusUnprocessableEntity},
		{"a used link", func(s *epochStore, _ uuid.UUID) { s.portal.tokens[auth.HashToken(resetToken)].used = true }, setupPassword, http.StatusGone, http.StatusGone},
		{"an invite's link", func(s *epochStore, _ uuid.UUID) { s.portal.tokens[auth.HashToken(resetToken)].purpose = "invite" }, setupPassword, http.StatusGone, http.StatusGone},
		{"a link older than a credential change", func(s *epochStore, id uuid.UUID) { s.users[id].AuthEpoch++ }, setupPassword, http.StatusGone, http.StatusGone},
		{"an account that lost its place after the check", func(s *epochStore, _ uuid.UUID) {
			s.after["CheckPasswordResetToken"] = func(s *epochStore) { s.portal.places[0].removed = true }
		}, setupPassword, 0, http.StatusGone},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			u := epochUser(t, "customer@example.com", 3)
			store := newEpochStore(u)
			store.placeOn(u.ID, uuid.New(), 100)
			store.addResetToken(auth.HashToken(resetToken), u.ID, time.Now().Add(time.Hour))
			store.sessions = []db.Session{{ID: uuid.New(), UserID: u.ID, ExpiresAt: time.Now().Add(time.Hour)}}
			if tc.prepare != nil {
				tc.prepare(store, u.ID)
			}
			a := newEpochApp(t, store, epochOptions{})
			if tc.check != 0 {
				resp := a.post(t, "/auth/password-reset/check", `{"token":"`+resetToken+`"}`)
				if body := decodeObject(t, resp); resp.StatusCode != tc.check || tc.check == http.StatusOK && body["email"] != u.Email {
					t.Fatalf("check = %d %v, want %d", resp.StatusCode, body, tc.check)
				}
			}
			resp := a.post(t, "/auth/password-reset", setupBody(resetToken, tc.password))
			if resp.StatusCode != tc.want {
				t.Fatalf("status = %d, want %d", resp.StatusCode, tc.want)
			}
			if tc.want == http.StatusGone {
				if body := decodeObject(t, resp); messageOf(body) != linkExpiredMsg {
					t.Errorf("message = %q, want the set-password link's", messageOf(body))
				}
			}
			done := tc.want == http.StatusNoContent
			if got := auth.CheckPassword(store.user(u.ID).PasswordHash, setupPassword) == nil; got != done {
				t.Errorf("new password set = %v, want %v", got, done)
			}
			if got := len(store.liveSessionsOf(u.ID)) == 0 && store.user(u.ID).AuthEpoch == 4; got != done {
				t.Errorf("sessions ended = %v, want %v", got, done)
			}
			if spent := store.tokenUsed(auth.HashToken(resetToken)); tc.name != "a used link" && spent != done {
				t.Errorf("link spent = %v, want %v", spent, done)
			}
			if got := slices.Contains(store.auditActions(), "password_reset"); got != done {
				t.Errorf("password_reset audited = %v, want %v", got, done)
			}
			if cookies := refreshCookies(resp); len(cookies) != 0 {
				t.Errorf("a session cookie was issued: %+v", cookies)
			}
		})
	}
}

// A request for a reset link is answered 202 with one text for every address before anything is
// looked up (portal.RequestReset does the work, after); past the in-flight bound the work is
// dropped and the answer is the same. An issued link is mailed once the request's slot is free.
func TestPasswordResetRequestAnswersAlike(t *testing.T) {
	t.Parallel()
	a := newEpochApp(t, newEpochStore(pendingUser("customer@example.com")), epochOptions{})
	var held []func()
	var asked []string
	a.setup.mailer, a.setup.resetSlots, a.setup.resetMailSlots = a.mail, make(chan struct{}, 2), make(chan struct{}, 1)
	a.setup.spawn = func(fn func()) { held = append(held, fn) }
	a.setup.requestReset = func(_ context.Context, _ portal.ResetRequestDeps, email, ip string) (portal.ResetLink, bool, func()) {
		asked = append(asked, email+" "+ip)
		return portal.ResetLink{Email: email}, true, nil
	}
	a.store.putSetting(portal.KeyPublicURL, `"https://portal.example.com"`)
	slotsAtSend := -1
	a.mail.onSend = func() { slotsAtSend = len(a.setup.resetSlots) }
	var first string
	for i, email := range []string{"customer@example.com", "nobody@example.com", "third@example.com"} {
		resp := a.post(t, "/auth/password-reset/request", `{"email":"`+email+`"}`)
		raw, _ := io.ReadAll(resp.Body)
		if i == 0 {
			first = string(raw)
		}
		if resp.StatusCode != http.StatusAccepted || string(raw) != first || strings.Contains(first, "customer@") {
			t.Errorf("%s: %d %s, want 202 and the first answer, naming no address", email, resp.StatusCode, raw)
		}
	}
	if len(held) != 2 || len(a.store.auditActions()) != 0 {
		t.Fatalf("work handed on %d times, audits %v; want 2 (the third is past the bound) and nothing done before", len(held), a.store.auditActions())
	}
	held[0]()
	if len(asked) != 1 || !strings.HasPrefix(asked[0], "customer@example.com ") || strings.HasSuffix(asked[0], " ") {
		t.Errorf("the work asked for %v, want the address and the client's address", asked)
	}
	// Two slots were taken and one is let go before the mail: its time holds no other request back.
	if !slices.Equal(a.mail.to, []string{"customer@example.com"}) || slotsAtSend != 1 {
		t.Errorf("mailed %v with %d request slots taken, want the link mailed after its own slot is free (1 left)", a.mail.to, slotsAtSend)
	}
}

// A pending account, and a service user, are refused like an unknown address: the same 401 and
// reason class.
func TestLoginRefusesAPendingAccountLikeAnUnknownOne(t *testing.T) {
	t.Parallel()
	service := pendingUser("backup-bot")
	service.AuthSource = authSourceService
	for _, u := range []db.User{pendingUser("invited@example.com"), service} {
		t.Run(u.Email, func(t *testing.T) { loginRefusedAsUnknown(t, u) })
	}
}

func loginRefusedAsUnknown(t *testing.T, u db.User) {
	t.Parallel()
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
			`{"defaults":{"restore_limit":11}}`:                    "defaults.restore_limit",
			`{"defaults":{"restore_concurrency":0}}`:               "defaults.restore_concurrency",
			`{"defaults":{"restore_bwlimit":-1}}`:                  "defaults.restore_bwlimit",
			`{"defaults":{"colour":1}}`:                            "defaults.colour",
			`{"defaults":{"denied_permissions":["x"]}}`:            "defaults.denied_permissions",
			`{"defaults":{"denied_permissions":"user.read"}}`:      "defaults.denied_permissions",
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

	t.Run("the staff channel takes any enabled channel", func(t *testing.T) {
		t.Parallel()
		a := newApp(t)
		for _, body := range []string{`{"staff_channel_id":"` + offID.String() + `"}`, `{"staff_channel_id":"` + uuid.NewString() + `"}`} {
			status, resp := put(a, body)
			if details, _ := resp["details"].(map[string]any); status != http.StatusUnprocessableEntity || details["staff_channel_id"] == nil {
				t.Errorf("%s = %d %v, want 422 naming the field", body, status, resp)
			}
		}
		stale := `{"staff_channel_id":"` + smsID.String() + `","staff_channel_updated_at":"2026-01-01T00:00:00Z"}`
		if status, resp := put(a, stale); status != http.StatusConflict || resp["error"] != "channel_changed" {
			t.Errorf("a stale channel = %d %v, want 409 channel_changed", status, resp)
		}
		if status, resp := put(a, `{"staff_channel_id":"`+smsID.String()+`"}`); status != http.StatusOK || resp["staff_channel_id"] != smsID.String() {
			t.Errorf("a slack channel = %d %v, want 200 and the id", status, resp)
		}
		if status, resp := put(a, `{"staff_channel_id":null}`); status != http.StatusOK || resp["staff_channel_id"] != nil {
			t.Errorf("null = %d %v, want it cleared", status, resp)
		}
	})

	t.Run("a subset is written, merged, normalized and audited", func(t *testing.T) {
		t.Parallel()
		a := newApp(t)
		status, resp := put(a, `{"enabled":true,"public_url":"https://portal.example.com/","mail_channel_id":"`+chanID.String()+`","defaults":{"invite_days":14,"restore_bwlimit":2048,"denied_permissions":["backup.create"]}}`)
		ready, _ := resp["ready"].(map[string]any)
		defaults, _ := resp["defaults"].(map[string]any)
		if status != http.StatusOK || resp["enabled"] != true || resp["public_url"] != "https://portal.example.com" ||
			resp["mail_channel_id"] != chanID.String() || ready["public_url"] != true || ready["mail"] != true ||
			defaults["invite_days"] != float64(14) || defaults["snapshot_limit"] != float64(3) || defaults["people_limit"] != float64(5) ||
			defaults["restore_limit"] != float64(3) || defaults["restore_concurrency"] != float64(2) || defaults["restore_bwlimit"] != float64(2048) ||
			fmt.Sprint(defaults["denied_permissions"]) != "[backup.create]" {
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
		if status, body := send(); status != http.StatusOK || body["sent"] != true || body["sent_to"] != caller.Email || len(a.mail.to) != 1 || a.mail.to[0] != caller.Email {
			t.Errorf("with a channel = %d %v to %v, want 200 sent to the caller", status, body, a.mail.to)
		}
		a.mail.err = errTestSMTP
		status, body := send()
		if status != http.StatusBadGateway || body["error"] != "send_failed" || messageOf(body) != portalTestMailFailed || strings.Contains(messageOf(body), errTestSMTP.Error()) {
			t.Errorf("a failing server = %d %v, want 502 with the fixed message", status, body)
		}
	})

	t.Run("the test notice goes through the staff channel, not the mail channel", func(t *testing.T) {
		t.Parallel()
		config, err := crypto.Encrypt(`{"url":"https://hooks.example.com/PROBE-SECRET"}`, testEncryptionKey)
		if err != nil {
			t.Fatal(err)
		}
		a := newApp(t)
		hookID := uuid.New()
		hook := db.NotificationChannel{ID: hookID, Name: "hook01", Enabled: true, ChannelType: "webhook", ConfigEncrypted: config}
		a.store.putChannel(hookID, hook)
		reg := notifications.NewRegistry()
		a.portalAdmin.registry, a.portalAdmin.encryptionKey = reg, testEncryptionKey
		send := func(answer error) (int, map[string]any) {
			reg.Register(failingDispatcher{err: answer})
			resp := a.send(t, http.MethodPost, "/portal-admin/settings/test-notice", "", map[string]string{"X-Test-Acting-User": uuid.NewString()}, 20*time.Second)
			return resp.StatusCode, decodeObject(t, resp)
		}
		put(a, `{"mail_channel_id":"`+chanID.String()+`"}`)
		if status, body := send(nil); status != http.StatusConflict || body["error"] != "staff_channel_not_set_up" {
			t.Errorf("with only a mail channel = %d %v, want 409 staff_channel_not_set_up", status, body)
		}
		put(a, `{"staff_channel_id":"`+hookID.String()+`"}`)
		if status, body := send(nil); status != http.StatusOK || body["sent_to"] != "hook01" || len(a.mail.to) != 0 {
			t.Errorf("with a staff channel = %d %v, mail to %v; want 200 through hook01 alone", status, body, a.mail.to)
		}
		status, body := send(errors.New("dial https://hooks.example.com/PROBE-SECRET: refused"))
		if status != http.StatusBadGateway || body["error"] != "send_failed" || strings.Contains(messageOf(body), "PROBE-SECRET") {
			t.Errorf("a failing channel = %d %v, want 502 and nothing the target said", status, body)
		}
		hook.Enabled = false
		a.store.putChannel(hookID, hook)
		if status, _ := send(nil); status != http.StatusConflict {
			t.Errorf("a channel since disabled = %d, want 409", status)
		}
		if rows, _ := auditOf(a, "portal_test_notice"); len(rows) != 1 {
			t.Errorf("%d portal_test_notice rows, want the one that was sent", len(rows))
		}
	})
}

// A restore bandwidth limit above 0 rides on every portal restore and can lift a cluster's own, so a
// new one needs manage:storage install-wide; saving the stored one back, or 0, needs manage:portal only.
func TestPortalRestoreBandwidthNeedsManageStorage(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		stored, sent string
		grants       []string
		want         int
	}{
		"a new limit without manage:storage": {"0", "2048", []string{"manage:portal"}, http.StatusForbidden},
		"the stored limit saved back":        {"2048", "2048", []string{"manage:portal"}, http.StatusOK},
		"no limit":                           {"2048", "0", []string{"manage:portal"}, http.StatusOK},
		"a new limit with manage:storage":    {"0", "2048", []string{"manage:portal", "manage:storage"}, http.StatusOK},
		"manage:storage on one cluster only": {"0", "2048", []string{"manage:portal", "manage:storage@" + uuid.NewString()}, http.StatusForbidden},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			store := newEpochStore()
			seed := `{"restore_bwlimit":` + tc.stored + `}`
			store.putSetting("portal.defaults", seed)
			a := newEpochApp(t, store, epochOptions{engine: newGrantEngine(tc.grants...)})
			resp := a.send(t, http.MethodPut, "/portal-admin/settings", `{"defaults":{"invite_days":14,"restore_bwlimit":`+tc.sent+`}}`,
				map[string]string{"X-Test-Acting-User": uuid.NewString()}, 20*time.Second)
			body := decodeObject(t, resp)
			stored, _ := store.setting("portal.defaults")
			refused := tc.want == http.StatusForbidden
			if resp.StatusCode != tc.want || refused && (string(stored) != seed || !strings.Contains(messageOf(body), "manage:storage")) {
				t.Errorf("PUT = %d %v, stored %s; want %d", resp.StatusCode, body, stored, tc.want)
			}
		})
	}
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

// Deleting a portal owner is refused with its machines; sent again with the refusal's confirm value it
// detaches them and deletes the account in one transaction, unless what the account owns changed (the
// pin, checked inside the transaction too) or the caller cannot see or manage one of them.
func TestDeleteUserThatOwnsMachines(t *testing.T) {
	t.Parallel()
	c1, c2 := uuid.New(), uuid.New()
	// grants: manage:portal and view:vm, each global (uuid.Nil) or on one cluster.
	grants := func(manage, view uuid.UUID) *permsEngine {
		perm := func(action, resource string, scope uuid.UUID) auth.ScopedPermission {
			if scope == uuid.Nil {
				return auth.ScopedPermission{Action: action, Resource: resource, ScopeType: "global"}
			}
			return auth.ScopedPermission{Action: action, Resource: resource, ScopeType: "cluster", ScopeID: scope.String()}
		}
		return &permsEngine{perms: []auth.ScopedPermission{perm("manage", "portal", manage), perm("view", "vm", view)}}
	}
	all := func(u uuid.UUID, ids []uuid.UUID) string { return ownedMachinesConfirm(u, ids) }
	first := func(u uuid.UUID, ids []uuid.UUID) string { return ownedMachinesConfirm(u, ids[:1]) }
	// handOverAfter hands the account another machine once the named statement has run: another
	// request's handover committing in between.
	handOverAfter := func(stmt string) func(*epochStore, uuid.UUID) {
		return func(s *epochStore, owner uuid.UUID) {
			done := false
			s.after[stmt] = func(s *epochStore) {
				if !done {
					done = true
					s.portal.owned = append(s.portal.owned, &fakeOwnedMachine{owner: owner, row: db.ListPortalMachinesOwnedByRow{
						ID: uuid.New(), ClusterID: c1, Vmid: 103, GuestType: "qemu"}})
				}
			}
		}
	}
	deletedMeanwhile := func(s *epochStore, owner uuid.UUID) {
		s.after["GetUserByID"] = func(s *epochStore) { delete(s.users, owner) }
	}
	otherKindOnTheVMID := func(s *epochStore, _ uuid.UUID) {
		s.mu.Lock()
		defer s.mu.Unlock()
		m := &s.portal.owned[0].row
		m.GuestRowType, m.GuestName, m.DisplayName = pgtype.Text{String: "lxc", Valid: true}, "linux10", "linux09"
	}
	for name, tc := range map[string]struct {
		machines    int       // the account owns one in c1, and a second in c2
		places      int       // and is a member of this many other machines, in c1
		manage      uuid.UUID // where the caller holds manage:portal and view:vm (uuid.Nil: everywhere)
		view        uuid.UUID
		confirm     func(uuid.UUID, []uuid.UUID) string
		prep        func(*epochStore, uuid.UUID)
		failOn      error
		lostCommit  bool // the COMMIT lands and its answer is lost
		want        int
		listed      int    // machines the refusal lists
		gated       bool   // and it carries a confirm value
		firstName   string // the name the refusal gives the first machine
		gone        bool   // the account is gone and owns no active machine afterwards
		audited     bool   // user_deleted, a detach row per machine and a removal row per place were written
		unconfirmed bool   // and each says the outcome is unconfirmed
	}{
		"nothing in the way":                   {want: http.StatusNoContent, gone: true, audited: true},
		"a member leaves its machines":         {places: 2, want: http.StatusNoContent, gone: true, audited: true},
		"another check":                        {failOn: &pgconn.PgError{Code: "23514", ConstraintName: "something_else"}, want: http.StatusInternalServerError},
		"a plain failure":                      {failOn: errRaceBug, want: http.StatusInternalServerError},
		"deleted by someone else meanwhile":    {prep: deletedMeanwhile, want: http.StatusNotFound, gone: true},
		"the same, sent with a confirm":        {prep: deletedMeanwhile, confirm: all, want: http.StatusNotFound, gone: true},
		"an owner is refused with a machine":   {machines: 1, want: http.StatusUnprocessableEntity, listed: 1, gated: true, firstName: "linux01"},
		"the confirm detaches and deletes":     {machines: 1, places: 1, confirm: all, want: http.StatusNoContent, gone: true, audited: true},
		"a lost commit answer":                 {machines: 1, places: 1, confirm: all, lostCommit: true, want: http.StatusServiceUnavailable, gone: true, audited: true, unconfirmed: true},
		"a confirm for fewer machines":         {machines: 2, confirm: first, want: http.StatusUnprocessableEntity, listed: 2, gated: true},
		"a handover before the detach":         {machines: 1, confirm: all, prep: handOverAfter("ListPortalMachinesOwnedBy"), want: http.StatusUnprocessableEntity, listed: 2, gated: true},
		"a handover between detach and delete": {machines: 1, places: 1, confirm: all, prep: handOverAfter("DetachPortalMachinesOwnedBy"), want: http.StatusUnprocessableEntity, listed: 2, gated: true},
		"a machine the caller cannot manage":   {machines: 2, manage: c1, want: http.StatusUnprocessableEntity, listed: 1},
		"nor one they cannot view, confirmed":  {machines: 2, view: c1, confirm: all, want: http.StatusUnprocessableEntity, listed: 1},
		"another kind on the VMID is unnamed":  {machines: 1, prep: otherKindOnTheVMID, want: http.StatusUnprocessableEntity, listed: 1, gated: true, firstName: "linux09"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			u, admin := pendingUser("owner@example.com"), epochUser(t, epochAdminEmail, 0)
			store := newEpochStore(u, admin)
			var owned []uuid.UUID
			for i, cluster := range []uuid.UUID{c1, c2}[:tc.machines] {
				owned = append(owned, store.ownMachine(u.ID, cluster, int32(101+i), "linux0"+string(rune('1'+i))).ID)
			}
			for i := range tc.places {
				store.placeOn(u.ID, c1, int32(301+i))
			}
			if tc.failOn != nil {
				store.failOn["DeleteUser"] = tc.failOn
			}
			if tc.lostCommit {
				store.commitErr, store.commitLands = errRaceTransient, true
			}
			if tc.prep != nil {
				tc.prep(store, u.ID)
			}
			a := newEpochApp(t, store, epochOptions{engine: grants(tc.manage, tc.view)})
			path := "/users/" + u.ID.String()
			if tc.confirm != nil {
				path += "?detach_machines=" + tc.confirm(u.ID, owned)
			}
			resp := a.send(t, http.MethodDelete, path, "", map[string]string{"X-Test-Acting-User": admin.ID.String()}, 20*time.Second)
			if resp.StatusCode != tc.want {
				t.Fatalf("status = %d, want %d", resp.StatusCode, tc.want)
			}
			active, places, exists := store.activeMachinesOf(u.ID), store.placesOf(u.ID), store.user(u.ID).ID != uuid.Nil
			if tc.gone && (exists || len(active) != 0 || places != 0) {
				t.Errorf("account still there %v, active machines %v, places %d; want it gone, off every machine", exists, active, places)
			}
			if !tc.gone && (!exists || len(active) < tc.machines || places != tc.places) {
				t.Errorf("a refusal changed something: account there %v, active machines %v, places %d", exists, active, places)
			}
			var detachRows, personRows, unconfirmedRows int
			for _, d := range store.auditDetailsWritten() {
				if strings.Contains(d, `"reason":"owner_deleted"`) {
					detachRows++
				}
				if strings.Contains(d, `"reason":"account_deleted"`) && strings.Contains(d, `"user_id":"`+u.ID.String()+`"`) {
					personRows++
				}
				if strings.Contains(d, `"outcome":"unconfirmed"`) {
					unconfirmedRows++
				}
			}
			if deleted := slices.Contains(store.auditActions(), "user_deleted"); deleted != tc.audited ||
				(tc.audited && (detachRows != tc.machines || personRows != tc.places)) {
				t.Errorf("audit = %v with %d detach and %d removal rows; want user_deleted %v, %d and %d",
					store.auditActions(), detachRows, personRows, tc.audited, tc.machines, tc.places)
			}
			if tc.unconfirmed && unconfirmedRows != tc.machines+tc.places+1 {
				t.Errorf("%d rows say unconfirmed, want every one of %d", unconfirmedRows, tc.machines+tc.places+1)
			}
			// Lock waits bounded first; the machines, then the account, as an invite takes them; the places
			// only once the account is held.
			steps := []string{"SetLocalLockTimeout", "DetachPortalMachinesOwnedBy", "LockUserForDelete", "RemovePortalMembershipsOf", "DeleteUser"}
			var order []string
			for _, st := range store.statements() {
				if slices.Contains(steps, st.name) {
					order = append(order, st.name)
				}
			}
			if tc.audited && !slices.Equal(order, steps) {
				t.Errorf("statements %v, want %v", order, steps)
			}
			if tc.want == http.StatusUnprocessableEntity {
				body := decodeObject(t, resp)
				details, _ := body["details"].(map[string]any)
				listed, _ := details["machines"].([]any)
				confirm, gated := details["confirm"].(string)
				if body["error"] != "owns_machines" || len(listed) != tc.listed || gated != tc.gated || details["hidden"] != !tc.gated {
					t.Fatalf("refusal = %v, want owns_machines listing %d, a confirm value %v", body, tc.listed, tc.gated)
				}
				if gated && (confirm != ownedMachinesConfirm(u.ID, active) || details["acknowledge_field"] != "detach_machines") {
					t.Errorf("confirm %q does not pin the %d machines the account owns now", confirm, len(active))
				}
				if first, _ := listed[0].(map[string]any); tc.firstName != "" && first["name"] != tc.firstName {
					t.Errorf("first machine named %v, want %s", first["name"], tc.firstName)
				}
			}
			if got := store.poolStatementsWhileTx(); len(got) != 0 {
				t.Errorf("pool statements while the transaction was open: %v", got)
			}
		})
	}
}

// Changing or deleting a channel the portal uses (invites, staff notices) also needs manage:portal.
func TestPortalMailChannelNeedsManagePortal(t *testing.T) {
	t.Parallel()
	portalChan, otherChan, staffChan := uuid.New(), uuid.New(), uuid.New()
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		for _, tc := range []struct {
			name, role string
			channel    uuid.UUID
			want       int
		}{
			{"the portal's channel, without manage:portal", "viewer", portalChan, http.StatusForbidden},
			{"another channel, without manage:portal", "viewer", otherChan, http.StatusNoContent},
			{"the portal's channel, with manage:portal", "admin", portalChan, http.StatusNoContent},
			{"the staff channel, without manage:portal", "viewer", staffChan, http.StatusForbidden},
		} {
			if method == http.MethodPut && tc.want == http.StatusNoContent {
				continue // the update's own body is not this test's subject
			}
			t.Run(method+" "+tc.name, func(t *testing.T) {
				t.Parallel()
				store := newEpochStore()
				store.putChannel(portalChan, db.NotificationChannel{Enabled: true, ChannelType: "email"})
				store.putChannel(otherChan, db.NotificationChannel{Enabled: true, ChannelType: "email"})
				store.putChannel(staffChan, db.NotificationChannel{Enabled: true, ChannelType: "slack"})
				store.putSetting("portal.mail_channel_id", `"`+portalChan.String()+`"`)
				store.putSetting("portal.staff_channel_id", `"`+staffChan.String()+`"`)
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
