package handlers

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"
)

// A code that signed someone in opens nothing else, on any route that takes one: whoever
// saw it typed, and has the password, would otherwise share it for a minute and a half.
func TestTOTP_ACodeIsAcceptedOnce(t *testing.T) {
	t.Parallel()
	user, plain := epochTOTPUser(t, epochLoginEmail, 0)
	a := newEpochApp(t, newEpochStore(user), epochOptions{totp: true})
	code, err := totp.GenerateCode(plain, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	signIn := func() *http.Response {
		return a.post(t, "/auth/totp/verify-login", `{"totp_pending_token":"`+epochFirstStep(t, a, epochLoginEmail)+`","code":"`+code+`"}`)
	}
	if resp := signIn(); resp.StatusCode != http.StatusOK {
		t.Fatalf("the first use answered %d, want 200", resp.StatusCode)
	}
	acting := map[string]string{"X-Test-Acting-User": user.ID.String()}
	for name, send := range map[string]func() *http.Response{
		"sign in": signIn,
		"disable": func() *http.Response {
			return a.send(t, http.MethodDelete, "/auth/totp", `{"code":"`+code+`"}`, acting, 20*time.Second)
		},
		"regenerate": func() *http.Response {
			return a.send(t, http.MethodPost, "/auth/totp/recovery-codes/regenerate", `{"code":"`+code+`"}`, acting, 20*time.Second)
		},
	} {
		want := http.StatusForbidden // a 401 of a signed-in request is sent again by the SPA, and counted twice
		if name == "sign in" {
			want = http.StatusUnauthorized
		}
		resp := send()
		if body := decodeObject(t, resp); resp.StatusCode != want || body["message"] != codeReused.message() {
			t.Errorf("%s with a used code answered %d %v, want %d %q", name, resp.StatusCode, body, want, codeReused.message())
		}
	}
	if n := len(a.store.named("ClearTOTPSecret")) + len(a.store.named("DeleteAllRecoveryCodes")); n != 0 {
		t.Errorf("a used code changed the second factor (%d statements)", n)
	}
	if _, rows := auditOf(a, "login_failed"); len(rows) != 1 || !strings.Contains(rows[0], `"reason":"code_reused"`) {
		t.Errorf("login_failed rows = %v, want one for the reused code", rows)
	}
}

// The password before a wrong code was right, so each one is on record, and so is the lock:
// under the account, with its kind and never the code.
func TestTOTP_WrongCodesAndTheirLockAreAudited(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ name, field, reason, budget string }{
		{"authenticator code", "code", "wrong_code", "authenticator"},
		{"recovery code", "recovery_code", "wrong_recovery_code", "recovery_code"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			user, plain := epochTOTPUser(t, epochLoginEmail, 0)
			a := newEpochApp(t, newEpochStore(user), epochOptions{totp: true})
			wrong := "ABCD2345"
			if tt.field == "code" {
				wrong = epochWrongCode(t, plain)
			}
			body := `{"totp_pending_token":"` + epochFirstStep(t, a, epochLoginEmail) + `","` + tt.field + `":"` + wrong + `"}`
			for i := 1; i <= totpLockoutThreshold; i++ {
				want := http.StatusUnauthorized
				if i == totpLockoutThreshold {
					want = http.StatusTooManyRequests
				}
				if resp := a.post(t, "/auth/totp/verify-login", body); resp.StatusCode != want {
					t.Fatalf("wrong code %d answered %d, want %d", i, resp.StatusCode, want)
				}
			}
			_, failed := auditOf(a, "login_failed")
			_, locked := auditOf(a, "login_locked")
			if len(failed) != totpLockoutThreshold || len(locked) != 1 {
				t.Fatalf("%d login_failed and %d login_locked rows, want %d and 1", len(failed), len(locked), totpLockoutThreshold)
			}
			if !strings.Contains(failed[0], `"method":"second_factor","reason":"`+tt.reason+`"`) || !strings.Contains(locked[0], `"budget":"`+tt.budget+`"`) {
				t.Errorf("rows = %s, %s; want reason %s and budget %s", failed[0], locked[0], tt.reason, tt.budget)
			}
			if all := strings.Join(append(failed, locked...), ""); strings.Contains(all, wrong) {
				t.Errorf("the code that was typed is in a row: %s", all)
			}
		})
	}

	t.Run("from a signed-in session", func(t *testing.T) {
		t.Parallel()
		user, plain := epochTOTPUser(t, epochLoginEmail, 0)
		a := newEpochApp(t, newEpochStore(user), epochOptions{totp: true})
		for range totpLockoutThreshold {
			a.send(t, http.MethodDelete, "/auth/totp", `{"code":"`+epochWrongCode(t, plain)+`"}`,
				map[string]string{"X-Test-Acting-User": user.ID.String()}, 20*time.Second)
		}
		if _, rows := auditOf(a, "totp_locked"); len(rows) != 1 || !strings.Contains(rows[0], `"route":"disable"`) {
			t.Errorf("totp_locked rows = %v, want one naming the route", rows)
		}
	})
}

// A code that cannot be marked used signs nobody in, and is not spent or counted: the same
// one works once Redis answers again.
func TestTOTP_ACodeThatCannotBeMarkedUsedIsRefused(t *testing.T) {
	t.Parallel()
	user, plain := epochTOTPUser(t, epochLoginEmail, 0)
	a := newEpochApp(t, newEpochStore(user), epochOptions{totp: true})
	body := epochVerifyBody(t, epochFirstStep(t, a, epochLoginEmail), plain)
	var down atomic.Bool
	a.rdb.AddHook(newRedisCmdHook("set", func(context.Context) error {
		if down.Load() {
			return errors.New("redis down")
		}
		return nil
	}))
	for _, tt := range []struct {
		down bool
		want int
	}{{true, http.StatusServiceUnavailable}, {false, http.StatusOK}} {
		down.Store(tt.down)
		if resp := a.post(t, "/auth/totp/verify-login", body); resp.StatusCode != tt.want {
			t.Fatalf("with Redis down %v: %d, want %d", tt.down, resp.StatusCode, tt.want)
		}
	}
	if _, rows := auditOf(a, "login_failed"); len(rows) != 0 {
		t.Errorf("login_failed rows = %v, want none", rows)
	}
}

// The code that turned 2FA on was typed too, so it does not sign anyone in either.
func TestTOTP_TheSetupCodeDoesNotSignIn(t *testing.T) {
	t.Parallel()
	user := epochUser(t, epochLoginEmail, 0)
	a := newEpochApp(t, newEpochStore(user), epochOptions{totp: true})
	acting := map[string]string{"X-Test-Acting-User": user.ID.String()}
	plain, _ := decodeObject(t, a.send(t, http.MethodPost, "/auth/totp/setup", `{"current_password":"`+racePassword+`"}`, acting, 20*time.Second))["secret"].(string)
	code, err := totp.GenerateCode(plain, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if resp := a.send(t, http.MethodPost, "/auth/totp/setup/verify", `{"code":"`+code+`"}`, acting, 20*time.Second); resp.StatusCode != http.StatusOK {
		t.Fatalf("setup answered %d, want 200", resp.StatusCode)
	}
	resp := a.post(t, "/auth/totp/verify-login", `{"totp_pending_token":"`+epochFirstStep(t, a, epochLoginEmail)+`","code":"`+code+`"}`)
	if body := decodeObject(t, resp); resp.StatusCode != http.StatusUnauthorized || body["message"] != codeReused.message() {
		t.Errorf("signing in with the setup's code answered %d %v, want 401 %q", resp.StatusCode, body, codeReused.message())
	}
}
