package portal_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"

	. "github.com/bigjakk/nexara/internal/portal" //nolint:revive,staticcheck // the tests read as the package's own
)

// A request mails a link only to a customer account the address names, audits a request for an
// account under it (never one for an address with no account, nor the address typed), and stops at
// the hour's and the day's bounds, apart from staff's; with the portal off nothing happens.
func TestRequestReset(t *testing.T) {
	t.Parallel()
	customer := func(w *inviteWorld) string {
		w.Members[w.AddUser("bob@example.com", false)] = []string{"control.start"}
		return "BOB@example.com"
	}
	tests := []struct {
		name    string
		prep    func(w *inviteWorld) (email string)
		outcome string // the audit row's; "": no row
	}{
		{"a customer, in any case", customer, "issued"},
		{"a customer staff sent the hour's links", func(w *inviteWorld) string {
			w.ResetLinksThisHour = MaxResetLinksPerHour
			return customer(w)
		}, "issued"},
		{"an address with no account", func(*inviteWorld) string { return "nobody@example.com" }, ""},
		{"an account that holds a role", func(w *inviteWorld) string {
			email := customer(w)
			w.Staff = map[uuid.UUID]bool{w.Users[0].ID: true}
			return email
		}, "not_eligible"},
		{"an account past the hour's requests", func(w *inviteWorld) string {
			w.ResetRequestsThisHour, w.ResetRequestsToday = MaxResetLinksPerHour, MaxResetLinksPerHour
			return customer(w)
		}, ""},
		{"an account past the day's requests", func(w *inviteWorld) string {
			w.ResetRequestsToday = MaxResetRequestsPerDay
			return customer(w)
		}, ""},
		{"the portal turned off", func(w *inviteWorld) string {
			delete(w.Settings, KeyEnabled)
			return customer(w)
		}, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newInviteWorld()
			w.Settings[KeyEnabled] = json.RawMessage(`true`)
			email := tc.prep(w)
			link, issued, _ := RequestReset(context.Background(), ResetRequestDeps{Config: w,
				Begin: func(_ context.Context, fn func(ResetRequestTx) error) error { return fn(w) }}, email, "192.0.2.10")
			if issued != (tc.outcome == "issued") || issued && (link.Email != "bob@example.com" || len(w.ResetTokens) != 1) || len(w.Sent) != 0 {
				t.Errorf("issued %t, link for %q, links %d, mails %d; want a link for the account's own address: %t, mailed by the caller",
					issued, link.Email, len(w.ResetTokens), len(w.Sent), tc.outcome == "issued")
			}
			rows := make([]string, 0, len(w.Audits))
			for _, a := range w.Audits {
				rows = append(rows, a.Action+" "+string(a.Details))
			}
			want := []string(nil)
			if tc.outcome != "" {
				want = []string{`password_reset_requested {"ip":"192.0.2.10","outcome":"` + tc.outcome + `"}`}
			}
			if strings.Join(rows, "|") != strings.Join(want, "|") {
				t.Errorf("audit rows %v, want %v", rows, want)
			}
		})
	}
}
