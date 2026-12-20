package handlers

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/auth"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// A first directory or SSO sign-in with the address of an invite's account nobody has
// taken up (no password yet) signs in to that account instead of being refused: it
// becomes the directory's or the provider's, linked as any, its set-password link is
// spent, nothing is created, and the adoption is audited under it. An SSO address the
// provider did not vouch for keeps the refusal and changes nothing.
func TestFirstDirectoryOrSSOSignInAdoptsAPendingInvitedAccount(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, source string
		verified     bool // the provider vouched for the address (SSO)
		adopts       bool
	}{
		{"a directory sign-in", "ldap", false, true},
		{"an SSO sign-in, the address verified", "oidc", true, true},
		{"an SSO sign-in, the address not verified", "oidc", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			invited := db.User{ID: uuid.New(), Email: "carol@example.com", DisplayName: "carol@example.com",
				IsActive: true, Role: "user", AuthSource: "local"}
			store := newEpochStore(invited)
			store.addSetupToken("hash-of-carols-link", invited.ID, time.Now().Add(time.Hour))
			a := newEpochApp(t, store, epochOptions{})
			a.auth.SetLDAPHandler(&LDAPHandler{queries: a.auth.queries})
			var signedIn db.User
			callProvision(t, a, func(c fiber.Ctx) error {
				if tc.source == "ldap" {
					signedIn, _ = a.auth.provisionLDAPUser(c, db.LdapConfig{ID: uuid.New()}, &auth.LDAPUser{
						DN: "uid=carol,ou=people,dc=example,dc=com", Email: "Carol@Example.com", EntryID: entryOfCarol}, "carol", nil)
				} else {
					signedIn, _, _ = a.oidc.provisionAndStoreExchange(c, db.OidcConfig{AutoProvision: true},
						&auth.OIDCUserInfo{Issuer: epochIssuer, Subject: epochSubject, Email: "Carol@Example.com", EmailVerified: tc.verified})
				}
				return c.SendStatus(http.StatusNoContent)
			})
			after := store.user(invited.ID)
			linked := after.LdapEntryID == entryOfCarol
			if tc.source == "oidc" {
				linked = after.OidcSubject == epochSubject
			}
			adopted := signedIn.ID == invited.ID && after.AuthSource == tc.source && linked
			if adopted != tc.adopts || store.userCount() != 1 || store.tokenUsed("hash-of-carols-link") != tc.adopts {
				t.Errorf("signed in to %v; the account is %s, linked %t, link spent %t, %d accounts; want adopted %t, one account",
					signedIn.ID, after.AuthSource, linked, store.tokenUsed("hash-of-carols-link"), store.userCount(), tc.adopts)
			}
			if rows, details := auditOf(a, "pending_account_adopted"); tc.adopts != (len(rows) == 1) ||
				tc.adopts && (rows[0].actor != invited.ID || !strings.Contains(details[0], `"method":"`+tc.source+`"`)) {
				t.Errorf("adoption audited as %v %v, want one row under the account naming %s: %t", rows, details, tc.source, tc.adopts)
			}
		})
	}
}

// An SSO adoption binds the identity with the account: a link that fails after it, as
// one an unverified sign-in of the address could race, leaves no unbound SSO account.
func TestSSOAdoptionBindsTheIdentityWithTheAccount(t *testing.T) {
	t.Parallel()
	invited := db.User{ID: uuid.New(), Email: "carol@example.com", DisplayName: "carol@example.com",
		IsActive: true, Role: "user", AuthSource: "local"}
	store := newEpochStore(invited)
	store.failOn["LinkOIDCIdentity"] = errRaceBug
	a := newEpochApp(t, store, epochOptions{})
	callProvision(t, a, func(c fiber.Ctx) error {
		_, _, _ = a.oidc.provisionAndStoreExchange(c, db.OidcConfig{AutoProvision: true},
			&auth.OIDCUserInfo{Issuer: epochIssuer, Subject: epochSubject, Email: invited.Email, EmailVerified: true})
		return c.SendStatus(http.StatusNoContent)
	})
	if after := store.user(invited.ID); after.AuthSource != "oidc" || after.OidcSubject != epochSubject {
		t.Errorf("the adopted account is %s, bound to %q; want an SSO account bound to the identity", after.AuthSource, after.OidcSubject)
	}
}

// A directory user who signs in with their address, as the sign-in page asks, reaches
// the directory past an invite's pending account of that address, and takes it over.
func TestLogin_ADirectoryAddressReachesThePendingAccountsDirectory(t *testing.T) {
	t.Parallel()
	invited := db.User{ID: uuid.New(), Email: "carol@example.com", DisplayName: "carol@example.com",
		IsActive: true, Role: "user", AuthSource: "local"}
	store := newEpochStore(invited)
	store.ldapConfig = &db.LdapConfig{ID: uuid.New(), Enabled: true}
	a := newEpochApp(t, store, epochOptions{})
	dir := fakeSignInDirectory{names: map[string]bool{invited.Email: true}, password: racePassword,
		entry: auth.LDAPUser{DN: "uid=carol,ou=people,dc=example,dc=com", Email: invited.Email, EntryID: entryOfCarol}}
	a.auth.SetLDAPHandler(&LDAPHandler{queries: a.auth.queries,
		signIn: func(auth.LDAPConfig) (ldapSignInSession, error) { return dir, nil }})
	if resp, body := a.loginAs(t, invited.Email, true); resp.StatusCode != http.StatusOK || store.user(invited.ID).AuthSource != "ldap" {
		t.Errorf("signing in with the address = %d %v, account now %s; want 200 and the invited account taken over",
			resp.StatusCode, body, store.user(invited.ID).AuthSource)
	}
}
