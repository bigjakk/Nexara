package portal

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bigjakk/nexara/internal/auth"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// inviteWorld is an in-memory InviteTx, ConfigQuerier and Mailer.
type inviteWorld struct {
	settings   map[string]json.RawMessage
	channel    *db.NotificationChannel
	users      []db.User
	pending    map[uuid.UUID]bool
	owner      uuid.UUID
	members    map[uuid.UUID][]string
	tokens     []db.InsertAccountSetupTokenParams
	superseded []uuid.UUID
	audits     []db.InsertAuditLogParams
	invites    int64 // audit rows the inviter already has this hour
	sent       []sentMail
	sendErr    error
	machine    uuid.UUID
	guest      string
}

type sentMail struct {
	to  string
	msg Message
}

const (
	hostURL = "https://portal.example.com"
	chanID  = "00000000-0000-4000-8000-0000000000aa"
)

func newInviteWorld() *inviteWorld {
	return &inviteWorld{
		settings: map[string]json.RawMessage{
			KeyPublicURL:   json.RawMessage(`"` + hostURL + `"`),
			KeyMailChannel: json.RawMessage(`"` + chanID + `"`),
		},
		channel: &db.NotificationChannel{Enabled: true, ChannelType: "email"},
		pending: map[uuid.UUID]bool{}, members: map[uuid.UUID][]string{},
		machine: uuid.New(), owner: uuid.New(), guest: "linux01",
	}
}

func (w *inviteWorld) deps() InviteDeps {
	return InviteDeps{
		Config: w, Mailer: w, Now: func() time.Time { return time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC) },
		Begin: func(_ context.Context, fn func(InviteTx) error) error { return fn(w) },
	}
}

func (w *inviteWorld) GetSetting(_ context.Context, a db.GetSettingParams) (db.Setting, error) {
	if v, ok := w.settings[a.Key]; ok {
		return db.Setting{Value: v}, nil
	}
	return db.Setting{}, pgx.ErrNoRows
}

func (w *inviteWorld) GetNotificationChannel(context.Context, uuid.UUID) (db.NotificationChannel, error) {
	if w.channel == nil {
		return db.NotificationChannel{}, pgx.ErrNoRows
	}
	return *w.channel, nil
}

func (w *inviteWorld) Send(_ context.Context, to string, m Message) error {
	if w.sendErr != nil {
		return w.sendErr
	}
	w.sent = append(w.sent, sentMail{to, m})
	return nil
}

func (w *inviteWorld) addUser(email string, pending bool) uuid.UUID {
	u := db.User{ID: uuid.New(), Email: email, AuthSource: "local", IsActive: true}
	w.users = append(w.users, u)
	w.pending[u.ID] = pending
	return u.ID
}

func (w *inviteWorld) InsertAuditLog(_ context.Context, p db.InsertAuditLogParams) error {
	w.audits = append(w.audits, p)
	return nil
}
func (w *inviteWorld) LockPortalInviter(context.Context, string) error { return nil }
func (w *inviteWorld) CountPortalInvitesSince(context.Context, db.CountPortalInvitesSinceParams) (int64, error) {
	return w.invites + int64(len(w.audits)), nil
}
func (w *inviteWorld) GetPortalMachineForInvite(_ context.Context, id uuid.UUID) (db.GetPortalMachineForInviteRow, error) {
	if id != w.machine {
		return db.GetPortalMachineForInviteRow{}, pgx.ErrNoRows
	}
	r := db.GetPortalMachineForInviteRow{ID: id, Vmid: 100, GuestName: w.guest}
	r.OwnerID.Bytes, r.OwnerID.Valid = w.owner, true
	return r, nil
}
func (w *inviteWorld) CountPortalMachineMembers(context.Context, uuid.UUID) (int64, error) {
	return int64(len(w.members)), nil
}
func (w *inviteWorld) FindInviteeAccounts(_ context.Context, email string) ([]db.FindInviteeAccountsRow, error) {
	var exact, other []db.FindInviteeAccountsRow
	for _, u := range w.users {
		row := db.FindInviteeAccountsRow{ID: u.ID, Email: u.Email, AuthSource: u.AuthSource, IsActive: u.IsActive, Pending: w.pending[u.ID]}
		switch {
		case u.Email == email:
			exact = append(exact, row)
		case strings.EqualFold(u.Email, email):
			other = append(other, row)
		}
	}
	return append(exact, other...), nil
}
func (w *inviteWorld) CreateUser(_ context.Context, a db.CreateUserParams) (db.User, error) {
	id := w.addUser(a.Email, a.PasswordHash == "")
	return db.User{ID: id, Email: a.Email}, nil
}
func (w *inviteWorld) GetUserByID(_ context.Context, id uuid.UUID) (db.User, error) {
	for _, u := range w.users {
		if u.ID == id {
			return u, nil
		}
	}
	return db.User{}, pgx.ErrNoRows
}
func (w *inviteWorld) SupersedePendingSetupTokens(_ context.Context, id uuid.UUID) error {
	w.superseded = append(w.superseded, id)
	return nil
}
func (w *inviteWorld) InsertAccountSetupToken(_ context.Context, a db.InsertAccountSetupTokenParams) error {
	w.tokens = append(w.tokens, a)
	return nil
}
func (w *inviteWorld) SetPortalMachineOwner(_ context.Context, a db.SetPortalMachineOwnerParams) (int64, error) {
	w.owner = a.OwnerID.Bytes
	return 1, nil
}
func (w *inviteWorld) AddPortalMachineMember(_ context.Context, a db.AddPortalMachineMemberParams) (int64, error) {
	if _, ok := w.members[a.UserID]; ok {
		return 0, nil
	}
	w.members[a.UserID] = a.Permissions
	return 1, nil
}

func (w *inviteWorld) invite(email string, staff bool) (InviteResult, error) {
	inviter := uuid.New()
	if !staff {
		inviter = w.addUser("member@example.com", false)
	}
	return Invite(context.Background(), w.deps(), InviteRequest{
		InviterID: inviter, InviterIsStaff: staff, MachineID: w.machine, Email: email,
		Role: RoleMember, Permissions: ps("control.start"), InviterPermissions: ps("control.start"),
	})
}

// A new address and an existing account get the same answer and the same mail.
func TestInviteSameAnswerForNewAndExisting(t *testing.T) {
	t.Parallel()
	w := newInviteWorld()
	w.addUser("bob@example.com", false)
	w.addUser("carol@example.com", true)
	for _, e := range []string{"alice@example.com", "bob@example.com", "carol@example.com"} {
		r, err := w.invite(e, false)
		if err != nil || r.Mail != MailSent {
			t.Fatalf("invite %s: %+v, %v; want sent for all three", e, r, err)
		}
	}
	// Only the new address and the pending account get a set-password link.
	links := 0
	for _, m := range w.sent {
		if strings.Contains(m.msg.Text, "/setup#token=") {
			links++
		}
	}
	if len(w.members) != 3 || links != 2 || len(w.tokens) != 2 {
		t.Errorf("members %d, links in mail %d, tokens stored %d, want 3, 2 and 2", len(w.members), links, len(w.tokens))
	}
}

func TestInviteTokenIsHashedAndNeverRecorded(t *testing.T) {
	t.Parallel()
	w := newInviteWorld()
	if _, err := w.invite("alice@example.com", true); err != nil {
		t.Fatal(err)
	}
	_, token, ok := strings.Cut(w.sent[0].msg.Text, "/setup#token=")
	if !ok {
		t.Fatalf("no link in %q", w.sent[0].msg.Text)
	}
	token = strings.Fields(token)[0]
	if len(token) < 43 || w.tokens[0].TokenHash != auth.HashToken(token) {
		t.Errorf("stored hash %q does not match the emailed token", w.tokens[0].TokenHash)
	}
	if want := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC); !w.tokens[0].ExpiresAt.Equal(want) {
		t.Errorf("expires %v, want the default 7 days: %v", w.tokens[0].ExpiresAt, want)
	}
	for _, a := range w.audits {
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
		{"member over the hourly cap", func(w *inviteWorld) { w.invites = MaxInvitesPerHourMember }, false, "a@example.com", ErrInviteRateLimited, ""},
		{"staff under their cap", func(w *inviteWorld) { w.invites = MaxInvitesPerHourMember }, true, "a@example.com", nil, MailSent},
		{"staff over theirs", func(w *inviteWorld) { w.invites = MaxInvitesPerHourStaff }, true, "a@example.com", ErrInviteRateLimited, ""},
		{"machine full", func(w *inviteWorld) {
			for range MaxPeoplePerMachine {
				w.members[uuid.New()] = nil
			}
		}, true, "a@example.com", ErrTooManyPeople, ""},
		{"no public address, new address (staff)", func(w *inviteWorld) { delete(w.settings, KeyPublicURL) }, true, "a@example.com", ErrInvitesNotSetUp, ""},
		{"no mail, existing account (staff): added, skipped", func(w *inviteWorld) { w.channel.Enabled = false; w.addUser("a@example.com", false) }, true, "a@example.com", nil, MailSkipped},
		{"no mail, existing account (member): refused like a new one", func(w *inviteWorld) { w.channel = nil; w.addUser("a@example.com", false) }, false, "a@example.com", ErrInvitesNotSetUp, ""},
		{"no mail, pending account (staff)", func(w *inviteWorld) { w.channel = nil; w.addUser("a@example.com", true) }, true, "a@example.com", ErrInvitesNotSetUp, ""},
		{"case-only difference matches the account", func(w *inviteWorld) { w.addUser("A@Example.com", false) }, false, "a@example.com", nil, MailSent},
		{"a deactivated account", func(w *inviteWorld) { w.addUser("a@example.com", false); w.users[len(w.users)-1].IsActive = false }, true, "a@example.com", ErrInvalidInvite, ""},
		{"the system account", func(w *inviteWorld) {
			w.addUser("a@example.com", false)
			w.users[len(w.users)-1].ID = auth.SystemUserID
		}, true, "a@example.com", ErrInvalidInvite, ""},
		{"two case variants name neither", func(w *inviteWorld) { w.addUser("A@example.com", false); w.addUser("a@EXAMPLE.com", false) }, false, "a@example.COM", ErrInvalidInvite, ""},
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
		})
	}
}

func TestInviteUnknownMachineAndOwnerRole(t *testing.T) {
	t.Parallel()
	w := newInviteWorld()
	_, err := Invite(context.Background(), w.deps(), InviteRequest{InviterID: uuid.New(), InviterIsStaff: true, MachineID: uuid.New(), Email: "a@example.com", Role: RoleMember})
	if !errors.Is(err, ErrNoAccess) {
		t.Errorf("unknown machine: err = %v, want ErrNoAccess", err)
	}
	res, err := Invite(context.Background(), w.deps(), InviteRequest{InviterID: uuid.New(), InviterIsStaff: true, MachineID: w.machine, Email: "owner2@example.com", Role: RoleOwner})
	if err != nil || w.owner != res.UserID || len(w.members) != 0 {
		t.Errorf("owner invite: err %v, owner set %v, members %d", err, w.owner == res.UserID, len(w.members))
	}
}

func TestInviteMailContent(t *testing.T) {
	t.Parallel()
	w := newInviteWorld()
	w.guest = `<script>alert(1)</script>`
	inviter := w.addUser("dana@example.com", false)
	w.addUser("staff-secret@example.com", false) // never appears in a handover mail
	if _, err := Invite(context.Background(), w.deps(), InviteRequest{InviterID: inviter, MachineID: w.machine, Email: "alice@example.com", Role: RoleMember}); err != nil {
		t.Fatal(err)
	}
	if _, err := Invite(context.Background(), w.deps(), InviteRequest{InviterID: uuid.New(), InviterIsStaff: true, MachineID: w.machine, Email: "erin@example.com", Role: RoleMember}); err != nil {
		t.Fatal(err)
	}
	member, handover := w.sent[0].msg, w.sent[1].msg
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
	w.sendErr = errors.New("smtp down")
	res, err := w.invite("alice@example.com", true)
	if err != nil || res.Mail != MailFailed || len(w.members) != 1 {
		t.Errorf("res %+v err %v members %d, want failed mail, no error, the member added", res, err, len(w.members))
	}
}

func TestInviteReplacesTheOldLinkOfAPendingAccount(t *testing.T) {
	t.Parallel()
	w := newInviteWorld()
	id := w.addUser("alice@example.com", true)
	if _, err := w.invite("alice@example.com", true); err != nil {
		t.Fatal(err)
	}
	if len(w.superseded) != 1 || w.superseded[0] != id || len(w.tokens) != 1 {
		t.Errorf("superseded %v tokens %d, want the old link spent and one new", w.superseded, len(w.tokens))
	}
}

func TestParseInviteAddress(t *testing.T) {
	t.Parallel()
	for in, ok := range map[string]bool{
		"alice@example.com": true, " alice+tag@example.com ": true,
		"": false, "alice": false, "Alice <alice@example.com>": false, `"a b"@example.com`: false,
		"a@b@example.com": false, "alice@example.com\r\nBcc: x@example.com": false, "a,b@example.com": false,
		"alice@example.com;x@example.com": false, strings.Repeat("a", 250) + "@example.com": false,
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
		{"an owner grants anything", InviteRequest{Role: RoleMember, Permissions: ps("control.stop"), InviterIsOwner: true}, nil},
		{"staff are not held to it", InviteRequest{Role: RoleOwner, InviterIsStaff: true}, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newInviteWorld()
			tc.req.InviterID, tc.req.MachineID, tc.req.Email = w.addUser("inviter@example.com", false), w.machine, "new@example.com"
			if _, err := Invite(context.Background(), w.deps(), tc.req); !errors.Is(err, tc.wants) {
				t.Errorf("err = %v, want %v", err, tc.wants)
			}
		})
	}
}
