package handlers

import (
	"go/ast"
	"go/token"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// The change-password lockout is read and written by the two routes that check the
// current password — ChangePassword, and ProveCurrentPassword for the two-factor
// setup — and by nothing else. In particular no path that ends a session — sign out,
// sign out everywhere, the revoke of one session, any revoke-all — may clear it:
// whoever holds a stolen token can end the sessions of the account it was stolen from
// (and, with the interactive-only routes, only with a live session), and a lock that
// such a revoke lifted would be a lock the guesser lifts for himself. Nor may the
// setup clear it, whose password does not change. The two tests below hold that, one
// by behaviour and one by shape.

// TestChangePassword_EndingSessionsDoesNotLiftTheLockout: lock the account, end its
// sessions the way the harness can — sign out everywhere — and the account is still
// locked, with the lock's own remaining time.
func TestChangePassword_EndingSessionsDoesNotLiftTheLockout(t *testing.T) {
	for _, kind := range []string{"redis", "memory"} {
		t.Run(kind, func(t *testing.T) {
			a, _ := lockoutApp(t, kind, raceOptions{})
			a.redis.Set(a.sessionKey(), "{}")
			a.lockoutArm(t)
			if status, _, _ := a.change(t, changeBody); status != http.StatusTooManyRequests {
				t.Fatalf("the account is not locked after %d wrong passwords (%d): this test proved nothing", passwordLockoutThreshold, status)
			}

			resp, _ := a.postAs(t, "/auth/logout-all", "{}", 10*time.Second)
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("sign out everywhere = %d, want 200: it must have ended the sessions for this test to mean anything", resp.StatusCode)
			}
			if !a.store.snapshot().IsRevoked {
				t.Fatal("sign out everywhere did not revoke the sessions, so this test proved nothing")
			}

			status, body, header := a.change(t, changeBody)
			if status != http.StatusTooManyRequests {
				t.Errorf("the right password after the sessions were ended = %d (%v), want 429: ending sessions must not lift the lock", status, body)
			}
			if got := header.Get("Retry-After"); got == "" || got == "0" {
				t.Errorf("Retry-After = %q, want the lock's remaining seconds", got)
			}
			if kind == "redis" {
				if !a.redis.Exists(passwordLockKey(a.store.user.ID)) {
					t.Error("the lock's key is gone from Redis after the sessions were ended")
				}
			}
		})
	}
}

// TestGuard_OnlyThePasswordRoutesTouchTheLockout holds the shape of the code to the
// rule above. The keys the lockout keeps appear in one file, and the operations that
// count an attempt, give it back or clear the count are called from the one function
// each of them belongs to — which ChangePassword and ProveCurrentPassword reach, each
// once, and only ChangePassword the clear. A new caller, or a second one in a handler
// that ends a session, fails here by name.
//
// The scan of the source finds the calls it is about, and fails when it finds none of
// one: a guard whose subject was renamed would otherwise go on passing.
func TestGuard_OnlyThePasswordRoutesTouchTheLockout(t *testing.T) {
	t.Run("the keys are written in one file", func(t *testing.T) {
		const owner = "internal/api/handlers/password_lockout.go"
		_, sources := authParsedSources(t)
		held := false
		for _, src := range sources {
			if !strings.Contains(string(src.text), "pwchange:") {
				continue
			}
			if src.rel != owner {
				t.Errorf("%s mentions the lockout's keys (pwchange:): only %s may, so that nothing else can read, clear or extend the lock", src.rel, owner)
			} else if strings.Contains(string(src.text), `"pwchange:fail:`) {
				held = true
			}
		}
		if !held {
			t.Errorf("%s no longer holds the lockout's keys: this guard has gone stale", owner)
		}
	})

	t.Run("who calls what", func(t *testing.T) {
		// callee name -> the functions that may call it. A selector call (x.name) for the
		// three store operations, which have common names; a plain or selector call for
		// the rest, whose names are the lockout's own.
		allowed := map[string][]string{
			"admitPasswordAttempt":   {"ChangePassword", "ProveCurrentPassword"},
			"handBackAttempt":        {"ChangePassword", "ProveCurrentPassword"},
			"forgetPasswordFailures": {"ChangePassword"},
			"lockoutStore":           {"admitPasswordAttempt", "handBackAttempt", "forgetPasswordFailures"},
			// and the second factor's and sign-in's lockouts, which count in the same stores
			// under keys of their own and are cleared only by a credential that verified, or
			// by the operator's `nexara reset-password` (ClearSignInLockout), which no request reaches.
			"reserve": {"admitPasswordAttempt", "admitTOTPAttempt", "admitLoginAttempt"},
			"release": {"handBackAttempt", "handBackLoginAttempt", "handBackTOTPAttempt"},
			"clear":   {"forgetPasswordFailures", "forgetTOTPFailures", "forgetLoginFailures", "ClearSignInLockout"},
		}
		selectorOnly := map[string]bool{"reserve": true, "release": true, "clear": true}
		// the store operations are implemented in password_lockout.go, where a method
		// named like one may call another of the store's: only its callers are checked.
		seen := map[string][]string{}

		_, sources := authParsedSources(t)
		for _, src := range sources {
			if filepath.ToSlash(filepath.Dir(src.rel)) != "internal/api/handlers" {
				continue
			}
			file := src.file
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil {
					continue
				}
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					call, ok := n.(*ast.CallExpr)
					if !ok {
						return true
					}
					var name string
					switch f := call.Fun.(type) {
					case *ast.Ident:
						name = f.Name
					case *ast.SelectorExpr:
						name = f.Sel.Name
					default:
						return true
					}
					if _, watched := allowed[name]; !watched {
						return true
					}
					if _, isSelector := call.Fun.(*ast.SelectorExpr); selectorOnly[name] && !isSelector {
						return true // the builtin clear, or a local function of the same name
					}
					seen[name] = append(seen[name], fn.Name.Name)
					if !slices.Contains(allowed[name], fn.Name.Name) {
						t.Errorf("%s calls %s: only %v may — the lockout's state is touched by the two password routes and by nothing that ends a session",
							fn.Name.Name, name, allowed[name])
					}
					return true
				})
			}
		}
		for name := range allowed {
			if len(seen[name]) == 0 {
				t.Errorf("the scan found no call of %s: this guard has gone stale", name)
			}
		}
		// Each entry point is called exactly once by each function allowed it: a second
		// call would be a second place that decides what becomes of the count.
		for _, name := range []string{"admitPasswordAttempt", "handBackAttempt", "forgetPasswordFailures"} {
			if got, want := seen[name], allowed[name]; !slices.Equal(slices.Sorted(slices.Values(got)), want) {
				t.Errorf("%s is called from %v, want exactly once from each of %v", name, got, want)
			}
		}
	})
}

// TestGuard_ADirectorySignInFailureLogsNothingTyped: the directory checks' log calls
// (tryLDAPLogin's, and the two-factor setup's ProveDirectoryPassword) pass none of what
// was typed (the identifier is sometimes a password), and none from the search on passes
// a raw err: the search's and the bind's error text can carry the search filter, and
// with it what was typed. typed nil means every parameter. The functions that answer or
// finish a directory sign-in without a search of their own (directorySignInNotChecked,
// FinishDirectorySignInAfterSecondFactor, whose entry carries the typed name) pass no
// raw err at all.
func TestGuard_ADirectorySignInFailureLogsNothingTyped(t *testing.T) {
	t.Parallel()
	_, sources := authParsedSources(t)
	noSearch := map[string]bool{"directorySignInNotChecked": true, "FinishDirectorySignInAfterSecondFactor": true}
	for name, only := range map[string][]string{"tryLDAPLogin": nil, "ProveDirectoryPassword": {"password"},
		"directorySignInNotChecked": {}, "FinishDirectorySignInAfterSecondFactor": {"e"}} {
		var fn *ast.FuncDecl
		for _, src := range sources {
			if src.rel != "internal/api/handlers/auth.go" {
				continue
			}
			for _, d := range src.file.Decls {
				if f, ok := d.(*ast.FuncDecl); ok && f.Name.Name == name {
					fn = f
				}
			}
		}
		if fn == nil {
			t.Fatalf("%s not found: this guard has gone stale", name)
		}
		typed := map[string]bool{}
		for _, field := range fn.Type.Params.List {
			for _, n := range field.Names {
				typed[n.Name] = only == nil || slices.Contains(only, n.Name)
			}
		}
		var bind, search token.Pos // the first directory call that sees the typed name, and the bind
		logs := 0
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			switch sel.Sel.Name {
			case "Authenticate":
				bind = call.Pos()
			case "Search":
				if !search.IsValid() {
					search = call.Pos()
				}
			}
			if x, ok := sel.X.(*ast.Ident); !ok || (x.Name != "slog" && x.Name != "logger") {
				return true
			}
			logs++
			for _, arg := range call.Args {
				id, ok := arg.(*ast.Ident)
				switch {
				case !ok:
				case typed[id.Name]:
					t.Errorf("%s logs %s, what the caller typed", name, id.Name)
				case id.Name == "err" && (noSearch[name] || search.IsValid() && call.Pos() > search):
					t.Errorf("%s logs a raw err from the search on, whose text can carry the typed identifier", name)
				}
			}
			return true
		})
		if !noSearch[name] && (!bind.IsValid() || !search.IsValid()) || logs == 0 {
			t.Fatalf("%s: found the search: %t, the bind: %t, log calls: %d: this guard has gone stale", name, search.IsValid(), bind.IsValid(), logs)
		}
	}
}
