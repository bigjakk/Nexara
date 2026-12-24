package portal_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/auth"
	. "github.com/bigjakk/nexara/internal/portal" //nolint:revive,staticcheck // the invite tests read as the package's own
	"github.com/bigjakk/nexara/internal/portal/portaltest"
)

type inviteWorld struct{ *portaltest.InviteWorld }

func newInviteWorld() *inviteWorld { return &inviteWorld{portaltest.NewInviteWorld()} }

const hostURL = portaltest.HostURL

func (w *inviteWorld) invite(email string, staff bool) (InviteResult, error) {
	inviter := uuid.New()
	if !staff {
		inviter = w.AddUser("member@example.com", false)
	}
	return Invite(context.Background(), w.Deps(), InviteRequest{
		InviterID: inviter, InviterIsStaff: staff, MachineID: w.Machine, Email: email,
		Role: RoleMember, Permissions: ps("control.start"), InviterPermissions: ps("control.start"),
	})
}

// A new address and an existing account get the same answer and the same mail.
func TestInviteSameAnswerForNewAndExisting(t *testing.T) {
	t.Parallel()
	w := newInviteWorld()
	w.AddUser("bob@example.com", false)
	w.AddUser("carol@example.com", true)
	for _, e := range []string{"alice@example.com", "bob@example.com", "carol@example.com"} {
		r, err := w.invite(e, false)
		if err != nil || r.Mail != MailSent {
			t.Fatalf("invite %s: %+v, %v; want sent for all three", e, r, err)
		}
	}
	// Only the new address and the pending account get a set-password link.
	links := 0
	for _, m := range w.Sent {
		if strings.Contains(m.Msg.Text, "/setup#token=") {
			links++
		}
	}
	if len(w.Members) != 3 || links != 2 || len(w.Tokens) != 2 {
		t.Errorf("members %d, links in mail %d, tokens stored %d, want 3, 2 and 2", len(w.Members), links, len(w.Tokens))
	}
}

func TestInviteTokenIsHashedAndNeverRecorded(t *testing.T) {
	t.Parallel()
	w := newInviteWorld()
	if _, err := w.invite("alice@example.com", true); err != nil {
		t.Fatal(err)
	}
	_, token, ok := strings.Cut(w.Sent[0].Msg.Text, "/setup#token=")
	if !ok {
		t.Fatalf("no link in %q", w.Sent[0].Msg.Text)
	}
	token = strings.Fields(token)[0]
	if len(token) < 43 || w.Tokens[0].TokenHash != auth.HashToken(token) {
		t.Errorf("stored hash %q does not match the emailed token", w.Tokens[0].TokenHash)
	}
	if want := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC); !w.Tokens[0].ExpiresAt.Equal(want) {
		t.Errorf("expires %v, want the default 7 days: %v", w.Tokens[0].ExpiresAt, want)
	}
	for _, a := range w.Audits {
		if strings.Contains(string(a.Details), token) || strings.Contains(string(a.Details), "alice") || a.Action != "portal_invite" {
			t.Errorf("audit row %s %s holds the token or the address", a.Action, a.Details)
		}
	}
}

func TestInviteCapsAndSetup(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		setup func(w *inviteWorld)
		staff bool
		email string
		want  error
		mail  MailOutcome
	}{
		{"member over the hourly cap", func(w *inviteWorld) { w.Invites = MaxInvitesPerHourMember }, false, "a@example.com", ErrInviteRateLimited, ""},
		{"member over the machine's hourly cap", func(w *inviteWorld) { w.MachineInvites = MaxInvitesPerHourMachine }, false, "a@example.com", ErrInviteRateLimited, ""},
		{"member over the daily cap", func(w *inviteWorld) { w.InvitesDay = MaxInvitesPerDayMember }, false, "a@example.com", ErrInviteRateLimited, ""},
		{"staff are not held to the daily cap", func(w *inviteWorld) { w.InvitesDay = MaxInvitesPerDayMember }, true, "a@example.com", nil, MailSent},
		{"member over the machine's daily cap", func(w *inviteWorld) { w.MachineInvitesDay = MaxInvitesPerDayMachine }, false, "a@example.com", ErrInviteRateLimited, ""},
		{"a 4th mail to one address in a day (a member)", func(w *inviteWorld) { w.AddressInvites = MaxInvitesPerDayAddress }, false, "a@example.com", ErrInviteRateLimited, ""},
		{"a 4th mail to one address (staff)", func(w *inviteWorld) { w.AddressInvites = MaxInvitesPerDayAddress }, true, "a@example.com", nil, MailSent},
		{"staff are not held to the machine cap", func(w *inviteWorld) { w.MachineInvites = MaxInvitesPerHourMachine }, true, "a@example.com", nil, MailSent},
		{"staff under their cap", func(w *inviteWorld) { w.Invites = MaxInvitesPerHourMember }, true, "a@example.com", nil, MailSent},
		{"staff over theirs", func(w *inviteWorld) { w.Invites = MaxInvitesPerHourStaff }, true, "a@example.com", ErrInviteRateLimited, ""},
		{"machine full", func(w *inviteWorld) {
			w.PeopleLimit = 2
			for range 2 {
				w.Members[uuid.New()] = nil
			}
		}, true, "a@example.com", ErrTooManyPeople, ""},
		{"a resend to a member already there, over a lowered limit", func(w *inviteWorld) {
			w.PeopleLimit = 0
			w.Members[w.AddUser("a@example.com", true)] = nil
		}, true, "a@example.com", nil, MailSent},
		{"a limit of 0 invites nobody", func(w *inviteWorld) { w.PeopleLimit = 0 }, true, "a@example.com", ErrTooManyPeople, ""},
		{"no public address, new address (staff)", func(w *inviteWorld) { delete(w.Settings, KeyPublicURL) }, true, "a@example.com", ErrInvitesNotSetUp, ""},
		{"no mail, existing account (staff): added, skipped", func(w *inviteWorld) { w.Channel.Enabled = false; w.AddUser("a@example.com", false) }, true, "a@example.com", nil, MailSkipped},
		{"no mail, existing account (member): refused like a new one", func(w *inviteWorld) { w.Channel = nil; w.AddUser("a@example.com", false) }, false, "a@example.com", ErrInvitesNotSetUp, ""},
		{"no mail, pending account (staff)", func(w *inviteWorld) { w.Channel = nil; w.AddUser("a@example.com", true) }, true, "a@example.com", ErrInvitesNotSetUp, ""},
		{"case-only difference matches the account", func(w *inviteWorld) { w.AddUser("A@Example.com", false) }, false, "a@example.com", nil, MailSent},
		{"a deactivated account", func(w *inviteWorld) { w.AddUser("a@example.com", false); w.Users[len(w.Users)-1].IsActive = false }, true, "a@example.com", ErrInvalidInvite, ""},
		{"a deactivated account (member): added like any other", func(w *inviteWorld) { w.AddUser("a@example.com", false); w.Users[len(w.Users)-1].IsActive = false }, false, "a@example.com", nil, MailSent},
		{"the system account", func(w *inviteWorld) {
			w.AddUser("a@example.com", false)
			w.Users[len(w.Users)-1].ID = auth.SystemUserID
		}, true, "a@example.com", ErrInvalidInvite, ""},
		{"two case variants name neither", func(w *inviteWorld) { w.AddUser("A@example.com", false); w.AddUser("a@EXAMPLE.com", false) }, false, "a@example.COM", ErrInvalidInvite, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newInviteWorld()
			tc.setup(w)
			res, err := w.invite(tc.email, tc.staff)
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if tc.want == nil && res.Mail != tc.mail {
				t.Errorf("mail = %q, want %q", res.Mail, tc.mail)
			}
			// The per-machine caps count the rows tagged via portal: a member's invite, never staff's.
			if tc.want == nil {
				d := string(w.Audits[len(w.Audits)-1].Details)
				if tagged := strings.Contains(d, `"via":"portal"`); tagged == tc.staff {
					t.Errorf("audit row %s: tagged via portal = %v, from staff = %v", d, tagged, tc.staff)
				}
			}
		})
	}
}

// A member's repeated invites of one address run into the per-address cap through the
// world's own audit rows, whatever the address's case.
func TestInviteAddressCapCountsOwnMails(t *testing.T) {
	t.Parallel()
	w := newInviteWorld()
	for i := range MaxInvitesPerDayAddress {
		email := "a@example.com"
		if i == 1 {
			email = "A@Example.com"
		}
		if _, err := w.invite(email, i == 0); err != nil {
			t.Fatalf("mail %d: %v", i+1, err)
		}
	}
	if _, err := w.invite("a@example.com", false); !errors.Is(err, ErrInviteRateLimited) {
		t.Fatalf("4th mail: err = %v, want ErrInviteRateLimited", err)
	}
}

// A lost unique index (23505) is retried once, a deadlock (40P01) a few times; past that the
// error comes back and no mail goes out.
func TestInviteRetriesLostRaces(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		failures []string
		wantErr  bool
		mails    int
	}{
		{"a deadlock once", []string{"40P01"}, false, 1},
		{"a deadlock four times", []string{"40P01", "40P01", "40P01", "40P01"}, true, 0},
		{"the unique index twice", []string{"23505", "23505"}, true, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newInviteWorld()
			w.BeginFailures = tc.failures
			_, err := w.invite("a@example.com", true)
			if (err != nil) != tc.wantErr || len(w.Sent) != tc.mails {
				t.Errorf("err = %v, mails = %d; want error %v, mails %d", err, len(w.Sent), tc.wantErr, tc.mails)
			}
		})
	}
}

// A resend names its account: once the address is someone else's or nobody's, nothing is made.
func TestInviteResendOfAChangedAddress(t *testing.T) {
	t.Parallel()
	w := newInviteWorld()
	_, err := Invite(context.Background(), w.Deps(), InviteRequest{InviterID: uuid.New(), InviterIsStaff: true,
		MachineID: w.Machine, Email: "old@example.com", Role: RoleOwner, InviteeID: uuid.New()})
	if !errors.Is(err, ErrInviteeChanged) || len(w.Users) != 0 || len(w.Sent) != 0 {
		t.Errorf("err = %v, %d accounts, %d mails; want refused with nothing made", err, len(w.Users), len(w.Sent))
	}
}

func TestInviteUnknownMachineAndOwnerRole(t *testing.T) {
	t.Parallel()
	w := newInviteWorld()
	_, err := Invite(context.Background(), w.Deps(), InviteRequest{InviterID: uuid.New(), InviterIsStaff: true, MachineID: uuid.New(), Email: "a@example.com", Role: RoleMember})
	if !errors.Is(err, ErrNoAccess) {
		t.Errorf("unknown machine: err = %v, want ErrNoAccess", err)
	}
	res, err := Invite(context.Background(), w.Deps(), InviteRequest{InviterID: uuid.New(), InviterIsStaff: true, MachineID: w.Machine, Email: "owner2@example.com", Role: RoleOwner})
	if err != nil || w.Owner != res.UserID || len(w.Members) != 0 {
		t.Errorf("owner invite: err %v, owner set %v, members %d", err, w.Owner == res.UserID, len(w.Members))
	}
}

func TestInviteMailContent(t *testing.T) {
	t.Parallel()
	w := newInviteWorld()
	w.Guest = `<script>alert(1)</script>`
	inviter := w.AddUser("dana@example.com", false)
	w.AddUser("staff-secret@example.com", false) // never appears in a handover mail
	if _, err := Invite(context.Background(), w.Deps(), InviteRequest{InviterID: inviter, MachineID: w.Machine, Email: "alice@example.com", Role: RoleMember}); err != nil {
		t.Fatal(err)
	}
	if _, err := Invite(context.Background(), w.Deps(), InviteRequest{InviterID: uuid.New(), InviterIsStaff: true, MachineID: w.Machine, Email: "erin@example.com", Role: RoleMember}); err != nil {
		t.Fatal(err)
	}
	member, handover := w.Sent[0].Msg, w.Sent[1].Msg
	if !strings.Contains(member.Text, "dana@example.com has given you access") {
		t.Errorf("a member invite names the inviting member: %q", member.Text)
	}
	if !strings.Contains(handover.Text, "Nexara has given you access") || strings.Contains(handover.Text, "staff-secret") {
		t.Errorf("a handover names the provider only: %q", handover.Text)
	}
	for _, m := range []Message{member, handover} {
		if !strings.Contains(m.HTML, `href="`+hostURL+`/setup#token=`) {
			t.Errorf("the HTML body lost the set-password link: %q", m.HTML)
		}
		if strings.Contains(m.HTML, "<script>") || !strings.Contains(m.HTML, "&lt;script&gt;") {
			t.Errorf("the HTML body does not escape the machine name: %q", m.HTML)
		}
	}
}

func TestInviteSendFailureIsNotAnError(t *testing.T) {
	t.Parallel()
	w := newInviteWorld()
	w.SendErr = errors.New("smtp down")
	res, err := w.invite("alice@example.com", true)
	if err != nil || res.Mail != MailFailed || len(w.Members) != 1 {
		t.Errorf("res %+v err %v members %d, want failed mail, no error, the member added", res, err, len(w.Members))
	}
}

func TestInviteReplacesTheOldLinkOfAPendingAccount(t *testing.T) {
	t.Parallel()
	w := newInviteWorld()
	id := w.AddUser("alice@example.com", true)
	if _, err := w.invite("alice@example.com", true); err != nil {
		t.Fatal(err)
	}
	if len(w.Superseded) != 1 || w.Superseded[0] != id || len(w.Tokens) != 1 {
		t.Errorf("superseded %v tokens %d, want the old link spent and one new", w.Superseded, len(w.Tokens))
	}
}

func TestParseInviteAddress(t *testing.T) {
	t.Parallel()
	for in, ok := range map[string]bool{
		"alice@example.com": true, " alice+tag@example.com ": true,
		"": false, "alice": false, "Alice <alice@example.com>": false, `"a b"@example.com`: false,
		"a@b@example.com": false, "alice@example.com\r\nBcc: x@example.com": false, "a,b@example.com": false,
		"alice@example.com;x@example.com": false, strings.Repeat("a", 250) + "@example.com": false,
		"\u0430lice@example.com": false, "alice@b\u00fccher.example": false, "alice@xn--bcher-kva.example": true,
	} {
		_, err := ParseInviteAddress(in)
		if (err == nil) != ok {
			t.Errorf("ParseInviteAddress(%q) err = %v, want ok=%v", in, err, ok)
		}
	}
}

// A non-staff inviter makes no owner and grants only what they hold; staff are not held to it.
func TestInviteEnforcesItsOwnLimits(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		req   InviteRequest
		wants error
	}{
		{"a member makes an owner", InviteRequest{Role: RoleOwner}, ErrForbidden},
		{"a member grants what they lack", InviteRequest{Role: RoleMember, Permissions: ps("control.stop"), InviterPermissions: ps("control.start")}, ErrForbidden},
		{"a member grants what they hold", InviteRequest{Role: RoleMember, Permissions: ps("control.start"), InviterPermissions: ps("control.start")}, nil},
		{"an owner grants anything", InviteRequest{Role: RoleMember, Permissions: ps("control.stop"), InviterPermissions: Held(true, nil, nil)}, nil},
		{"staff are not held to it", InviteRequest{Role: RoleOwner, InviterIsStaff: true}, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newInviteWorld()
			tc.req.InviterID, tc.req.MachineID, tc.req.Email = w.AddUser("inviter@example.com", false), w.Machine, "new@example.com"
			if _, err := Invite(context.Background(), w.Deps(), tc.req); !errors.Is(err, tc.wants) {
				t.Errorf("err = %v, want %v", err, tc.wants)
			}
		})
	}
}

func ps(s ...string) []Permission {
	out := make([]Permission, len(s))
	for i, v := range s {
		out[i] = Permission(v)
	}
	return out
}

type eventLog struct{ n int }

func (e *eventLog) ClusterEvent(context.Context, string, string, string, string, string) { e.n++ }

// The invite row's event waits for the commit: none while the transaction runs, none after a
// rollback, one after a commit.
func TestInviteRowIsAnnouncedOnlyAfterCommit(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		commitErr error
		want      int
	}{{"committed", nil, 1}, {"rolled back", errors.New("commit failed"), 0}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newInviteWorld()
			ev := &eventLog{}
			deps := w.Deps()
			deps.Events = ev
			deps.Begin = func(_ context.Context, fn func(InviteTx) error) error {
				if err := fn(w); err != nil {
					return err
				}
				if ev.n != 0 {
					return fmt.Errorf("announced %d events before the commit", ev.n)
				}
				return tc.commitErr
			}
			_, err := Invite(context.Background(), deps, InviteRequest{
				InviterID: uuid.New(), InviterIsStaff: true, MachineID: w.Machine, Email: "alice@example.com",
				Role: RoleMember, Permissions: ps("control.start"),
			})
			if (err != nil) != (tc.commitErr != nil) || ev.n != tc.want {
				t.Errorf("err %v, events %d; want error %v and %d events", err, ev.n, tc.commitErr != nil, tc.want)
			}
		})
	}
}

func TestDisplayAddress(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{"AMY@Example.COM": "amy@example.com", "amy@example.com": "amy@example.com", "Ämy@Example.com": "Ämy@Example.com"} {
		if got := DisplayAddress(in); got != want {
			t.Errorf("DisplayAddress(%q) = %q, want %q", in, got, want)
		}
	}
}
