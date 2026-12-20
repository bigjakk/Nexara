package handlers

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/auth"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// A device entry counts only for the identifier it was sealed for, whole, unexpired and not
// from the future, and the cookie keeps the newest three, the identifier signing in again
// replacing its own.
func TestLoginDeviceCookie(t *testing.T) {
	t.Parallel()
	h := &AuthHandler{jwtService: auth.NewJWTService("test-secret", time.Minute, time.Hour)}
	alice, account := h.loginSubject("alice@example.com"), db.User{ID: uuid.New()}
	now := time.Now()
	seal := func(subject uuid.UUID, issued time.Time) string {
		at, id := strconv.FormatInt(issued.Unix(), 10), account.ID.String()
		return "v1.nonce01." + at + "." + id + ".0." + h.loginDeviceSeal(subject, "nonce01", at, id, "0")
	}
	good := seal(alice, now)
	for _, tc := range []struct {
		name, entry string
		want        bool
	}{
		{"its own identifier", good, true},
		{"another identifier", seal(h.loginSubject("bob@example.com"), now), false},
		{"tampered", strings.Replace(good, ".0.", ".1.", 1), false},
		{"expired", seal(alice, now.Add(-loginDeviceLife)), false},
		{"issued in the future", seal(alice, now.Add(2*loginDeviceSkew)), false},
		{"malformed", strings.TrimSuffix(good, good[strings.LastIndex(good, "."):]), false},
	} {
		if _, live, sealed := h.loginDeviceEntry(tc.entry, alice, now); (live && sealed) != tc.want {
			t.Errorf("%s: counts for alice %t, want %t", tc.name, live && sealed, tc.want)
		}
	}

	app := fiber.New()
	app.Post("/:who", func(c fiber.Ctx) error {
		h.rememberLoginDevice(c, h.loginSubject(c.Params("who")), account)
		return nil
	})
	cookie := ""
	for _, who := range []string{"a", "b", "c", "c", "d"} {
		req := httptest.NewRequest(http.MethodPost, "/"+who, nil)
		req.Header.Set("Cookie", loginDeviceCookie+"="+cookie)
		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("Test: %v", err)
		}
		cookie = deviceCookieOf(resp)
	}
	entries := strings.Split(cookie, "~")
	counts := func(i int, who string) bool {
		_, live, sealed := h.loginDeviceEntry(entries[i], h.loginSubject(who), now)
		return live && sealed
	}
	if len(entries) != 3 || !counts(0, "d") || !counts(1, "c") || !counts(2, "b") {
		t.Errorf("after a, b, c, c and d the cookie holds %d entries; want d, c and b, newest first", len(entries))
	}
}

// deviceCookieOf is the device cookie a response sets, "" for none.
func deviceCookieOf(resp *http.Response) string {
	for _, c := range resp.Cookies() {
		if c.Name == loginDeviceCookie {
			return c.Value
		}
	}
	return ""
}

// A browser that has signed in keeps its own budget: ten failures from elsewhere lock the
// identifier (a directory account's entry too, typed by another name) for everyone but it,
// ten failures from it lock only it, and a bump of the account's auth epoch (a password
// change, a sign-out everywhere) ends its trust.
func TestLogin_ATrustedDeviceKeepsItsOwnBudget(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, email, attacker string }{
		{"a local account", epochLoginEmail, epochLoginEmail},
		{"a directory account by its address", "carol@example.com", "carol"},
		{"a directory account by its uid", "carol", "carol@example.com"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			a, owner := directoryAccountFixtureUser(t)
			if tc.attacker == tc.email {
				local := epochUser(t, epochLoginEmail, 0)
				a, owner = newEpochApp(t, newEpochStore(local), epochOptions{}), local.ID
			}
			login := func(name, cookie string, right bool) (int, string) {
				password := racePassword + "-wrong"
				if right {
					password = racePassword
				}
				headers := map[string]string{}
				if cookie != "" {
					headers["Cookie"] = loginDeviceCookie + "=" + cookie
				}
				resp := a.send(t, http.MethodPost, "/auth/login", `{"email":"`+name+`","password":"`+password+`"}`, headers, 20*time.Second)
				return resp.StatusCode, deviceCookieOf(resp)
			}
			_, mine := login(tc.email, "", true)
			_, other := login(tc.email, "", true)
			for range loginLockoutThreshold {
				login(tc.attacker, "", false)
			}
			if got, _ := login(tc.email, "", true); got != http.StatusTooManyRequests {
				t.Errorf("the right password from a new browser = %d, want 429", got)
			}
			if got, _ := login(tc.email, mine, true); got != http.StatusOK {
				t.Errorf("the right password from a browser that signed in = %d, want 200", got)
			}
			for range loginLockoutThreshold {
				login(tc.email, mine, false)
			}
			if got, _ := login(tc.email, mine, true); got != http.StatusTooManyRequests {
				t.Errorf("the right password from the browser that failed ten times = %d, want 429", got)
			}
			if rows, details := auditOf(a, "login_locked"); len(rows) == 0 || !strings.Contains(details[len(details)-1], `"budget":"device"`) {
				t.Errorf("the browser's lock was audited as %v, want its row to say it is the device's budget", details)
			}
			a.store.bump(owner)
			if got, _ := login(tc.email, other, true); got != http.StatusTooManyRequests {
				t.Errorf("the right password from another browser after the epoch moved = %d, want 429", got)
			}
		})
	}
}

// A directory account's 2FA setup proves its password in the sign-in's budgets, so a
// trusted browser keeps its own there too: ten failures from elsewhere do not stop it.
func TestTOTPSetup_ATrustedDeviceKeepsItsOwnBudget(t *testing.T) {
	t.Parallel()
	a, carol, _ := directorySetupApp(t, "carol@example.com")
	device := deviceCookieOf(a.post(t, "/auth/login", `{"email":"carol","password":"`+racePassword+`"}`))
	for range loginLockoutThreshold {
		a.loginAs(t, "carol", false)
	}
	headers := map[string]string{"X-Test-Acting-User": carol.ID.String(), "Cookie": loginDeviceCookie + "=" + device}
	if got := a.send(t, http.MethodPost, "/auth/totp/setup", `{"current_password":"`+racePassword+`"}`, headers, 20*time.Second).StatusCode; got != http.StatusOK {
		t.Errorf("the setup from the trusted browser after ten failures elsewhere = %d, want 200", got)
	}
}

// directoryAccountFixtureUser is carol's directory account, found by her uid and her
// address alike, and its id.
func directoryAccountFixtureUser(t *testing.T) (*epochApp, uuid.UUID) {
	t.Helper()
	a, carol := directoryAccountFixture(t, "")
	dir := fakeSignInDirectory{names: map[string]bool{"carol": true, carol.Email: true}, password: racePassword,
		entry: auth.LDAPUser{DN: "uid=carol,ou=people,dc=example,dc=com", Email: carol.Email}}
	a.auth.SetLDAPHandler(&LDAPHandler{queries: a.auth.queries,
		signIn: func(auth.LDAPConfig) (ldapSignInSession, error) { return dir, nil }})
	return a, carol.ID
}
