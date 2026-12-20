package portaltest

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/portal"
)

// SentMail is one email an InviteWorld was asked to send.
type SentMail struct {
	To  string
	Msg portal.Message
}

// Fixed values of an InviteWorld's settings.
const (
	HostURL = "https://portal.example.com"
	ChanID  = "00000000-0000-4000-8000-0000000000aa"
)

// InviteWorld is an in-memory portal.InviteTx, portal.ConfigQuerier and portal.Mailer: the invite
// service's database and mail server, for the invite's own tests and for the staff routes that
// run it inside their transaction. Test support only.
type InviteWorld struct {
	Settings    map[string]json.RawMessage
	Channel     *db.NotificationChannel
	Users       []db.User
	Pending     map[uuid.UUID]bool
	Owner       uuid.UUID
	Members     map[uuid.UUID][]string
	Tokens      []db.InsertAccountSetupTokenParams
	Superseded  []uuid.UUID
	ResetTokens []db.InsertPasswordResetTokenParams
	// ResetSuperseded are the accounts whose reset links a new one replaced, in order.
	ResetSuperseded []uuid.UUID
	// Staff are the accounts that hold a role: no customer accounts, as GetPasswordResetAccount says.
	Staff map[uuid.UUID]bool
	// ResetLinksThisHour are the reset links staff sent the accounts in the last hour, before this test's.
	ResetLinksThisHour int64
	// ResetRequestsThisHour and ResetRequestsToday are the password_reset_requested rows of the last
	// hour and of the day (the hour's included), before this test's.
	ResetRequestsThisHour, ResetRequestsToday int64
	Audits                                    []db.InsertAuditLogParams
	Invites                                   int64 // audit rows the inviter already has this hour
	MachineInvites                            int64 // audit rows the machine already has this hour
	// Rows older than an hour but inside the day (the hourly ones count in the day too).
	InvitesDay, MachineInvitesDay int64
	AddressInvites                int64 // invite mails the address was sent in the last day, from any machine
	Sent                          []SentMail
	SendErr                       error
	Machine                       uuid.UUID
	Cluster                       uuid.UUID
	Guest                         string   // the machine's stored display name
	PeopleLimit                   int32    // the machine's own people limit
	BeginFailures                 []string // Postgres codes the next transactions fail with, one each, before one runs
}

// NewInviteWorld is a world with a public address, an enabled email channel and one machine.
func NewInviteWorld() *InviteWorld {
	return &InviteWorld{
		Settings: map[string]json.RawMessage{
			portal.KeyPublicURL:   json.RawMessage(`"` + HostURL + `"`),
			portal.KeyMailChannel: json.RawMessage(`"` + ChanID + `"`),
		},
		Channel: &db.NotificationChannel{Enabled: true, ChannelType: "email"},
		Pending: map[uuid.UUID]bool{}, Members: map[uuid.UUID][]string{},
		Machine: uuid.New(), Owner: uuid.New(), Guest: "linux01", PeopleLimit: portal.MaxPeopleLimit,
	}
}

// Deps wires portal.Invite to the world, one fixed clock, no real transaction.
func (w *InviteWorld) Deps() portal.InviteDeps {
	return portal.InviteDeps{
		Config: w, Mailer: w, Now: func() time.Time { return time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC) },
		Begin: func(_ context.Context, fn func(portal.InviteTx) error) error {
			if len(w.BeginFailures) > 0 {
				code := w.BeginFailures[0]
				w.BeginFailures = w.BeginFailures[1:]
				return &pgconn.PgError{Code: code}
			}
			return fn(w)
		},
	}
}

// Snapshot returns what Restore puts back, as a failed transaction does.
func (w *InviteWorld) Snapshot() func() {
	saved := *w
	members := make(map[uuid.UUID][]string, len(w.Members))
	for k, v := range w.Members {
		members[k] = v
	}
	pending := make(map[uuid.UUID]bool, len(w.Pending))
	for k, v := range w.Pending {
		pending[k] = v
	}
	return func() { *w = saved; w.Members, w.Pending = members, pending }
}

func (w *InviteWorld) GetSetting(_ context.Context, a db.GetSettingParams) (db.Setting, error) {
	if v, ok := w.Settings[a.Key]; ok {
		return db.Setting{Value: v}, nil
	}
	return db.Setting{}, pgx.ErrNoRows
}

func (w *InviteWorld) GetNotificationChannel(context.Context, uuid.UUID) (db.NotificationChannel, error) {
	if w.Channel == nil {
		return db.NotificationChannel{}, pgx.ErrNoRows
	}
	return *w.Channel, nil
}

func (w *InviteWorld) Send(_ context.Context, to string, m portal.Message) error {
	if w.SendErr != nil {
		return w.SendErr
	}
	w.Sent = append(w.Sent, SentMail{to, m})
	return nil
}

// AddUser adds a local account, with no password yet when pending.
func (w *InviteWorld) AddUser(email string, pending bool) uuid.UUID {
	u := db.User{ID: uuid.New(), Email: email, DisplayName: email, AuthSource: "local", IsActive: true}
	if !pending {
		u.PasswordHash = "hash"
	}
	w.Users = append(w.Users, u)
	w.Pending[u.ID] = pending
	return u.ID
}

func (w *InviteWorld) InsertAuditLog(_ context.Context, p db.InsertAuditLogParams) error {
	w.Audits = append(w.Audits, p)
	return nil
}
func (w *InviteWorld) LockPortalInviter(context.Context, string) error { return nil }
func (w *InviteWorld) CountPortalInvitesSince(_ context.Context, a db.CountPortalInvitesSinceParams) (int64, error) {
	n := w.Invites + int64(len(w.Audits))
	if w.isDay(a.Since) {
		n += w.InvitesDay
	}
	return n, nil
}

// CountPortalMachineInvitesSince counts the machine's people's invites (via portal) this hour, or this day.
func (w *InviteWorld) CountPortalMachineInvitesSince(_ context.Context, a db.CountPortalMachineInvitesSinceParams) (int64, error) {
	n := w.MachineInvites
	for _, au := range w.Audits {
		if strings.Contains(string(au.Details), `"via":"portal"`) {
			n++
		}
	}
	if w.isDay(a.Since) {
		n += w.MachineInvitesDay
	}
	return n, nil
}

// CountPortalAddressInvitesSince counts the mails sent to the accounts the address names: the
// earlier ones (AddressInvites) and this world's own audit rows that name one.
func (w *InviteWorld) CountPortalAddressInvitesSince(_ context.Context, a db.CountPortalAddressInvitesSinceParams) (int64, error) {
	n := w.AddressInvites
	for _, au := range w.Audits {
		for _, u := range w.Users {
			var d struct {
				InviteeID string `json:"invitee_id"`
			}
			_ = json.Unmarshal(au.Details, &d)
			if d.InviteeID == u.ID.String() && strings.EqualFold(u.Email, a.Email) {
				n++
			}
		}
	}
	return n, nil
}

// isDay: the cut-off is a day back, not an hour (the fixed clock of Deps).
func (w *InviteWorld) isDay(since time.Time) bool {
	return since.Before(w.Deps().Now().Add(-2 * time.Hour))
}
func (w *InviteWorld) GetPortalMachineForInvite(_ context.Context, id uuid.UUID) (db.GetPortalMachineForInviteRow, error) {
	if id != w.Machine {
		return db.GetPortalMachineForInviteRow{}, pgx.ErrNoRows
	}
	r := db.GetPortalMachineForInviteRow{ID: id, ClusterID: w.Cluster, Vmid: 100, DisplayName: w.Guest, PeopleLimit: w.PeopleLimit}
	r.OwnerID.Bytes, r.OwnerID.Valid = w.Owner, true
	return r, nil
}
func (w *InviteWorld) CountPortalMachineMembers(context.Context, uuid.UUID) (int64, error) {
	return int64(len(w.Members)), nil
}

// FindInviteeAccounts answers as the query does: the exactly spelled address first, then the
// ones that differ only in case.
func (w *InviteWorld) FindInviteeAccounts(_ context.Context, email string) ([]db.FindInviteeAccountsRow, error) {
	var exact, other []db.FindInviteeAccountsRow
	for _, u := range w.Users {
		row := db.FindInviteeAccountsRow{ID: u.ID, Email: u.Email, AuthSource: u.AuthSource, IsActive: u.IsActive, Pending: w.Pending[u.ID]}
		switch {
		case u.Email == email:
			exact = append(exact, row)
		case strings.EqualFold(u.Email, email):
			other = append(other, row)
		}
	}
	return append(exact, other...), nil
}
func (w *InviteWorld) CreateUser(_ context.Context, a db.CreateUserParams) (db.User, error) {
	id := w.AddUser(a.Email, a.PasswordHash == "")
	return db.User{ID: id, Email: a.Email}, nil
}
func (w *InviteWorld) GetUserByID(_ context.Context, id uuid.UUID) (db.User, error) {
	for _, u := range w.Users {
		if u.ID == id {
			return u, nil
		}
	}
	return db.User{}, pgx.ErrNoRows
}
func (w *InviteWorld) SupersedePendingSetupTokens(_ context.Context, id uuid.UUID) error {
	w.Superseded = append(w.Superseded, id)
	return nil
}
func (w *InviteWorld) InsertAccountSetupToken(_ context.Context, a db.InsertAccountSetupTokenParams) error {
	w.Tokens = append(w.Tokens, a)
	return nil
}

// GetPasswordResetAccount answers as the query does, for the world's one machine: a customer is a
// local, active account holding no role that owns the machine or is a person on it.
func (w *InviteWorld) GetPasswordResetAccount(ctx context.Context, id uuid.UUID) (db.GetPasswordResetAccountRow, error) {
	u, err := w.GetUserByID(ctx, id)
	if err != nil {
		return db.GetPasswordResetAccountRow{}, err
	}
	_, member := w.Members[id]
	return db.GetPasswordResetAccountRow{ID: id, Email: u.Email, AuthEpoch: u.AuthEpoch, Pending: u.PasswordHash == "",
		Customer: u.AuthSource == "local" && u.IsActive && !w.Staff[id] && (member || id == w.Owner)}, nil
}

// CountPasswordResetLinksSince counts the bucket asked for: staff's (made by someone) or the
// person's own requests'.
func (w *InviteWorld) CountPasswordResetLinksSince(_ context.Context, a db.CountPasswordResetLinksSinceParams) (int64, error) {
	var n int64
	if a.ByStaff {
		n = w.ResetLinksThisHour
	}
	for _, t := range w.ResetTokens {
		if t.CreatedBy.Valid == a.ByStaff {
			n++
		}
	}
	return n, nil
}
func (w *InviteWorld) CountPasswordResetRequests(context.Context, uuid.UUID) (db.CountPasswordResetRequestsRow, error) {
	n := db.CountPasswordResetRequestsRow{LastHour: w.ResetRequestsThisHour, LastDay: w.ResetRequestsToday}
	for _, a := range w.Audits {
		if a.Action == "password_reset_requested" {
			n.LastHour++
			n.LastDay++
		}
	}
	return n, nil
}

// FindPasswordResetAccounts answers as FindInviteeAccounts does.
func (w *InviteWorld) FindPasswordResetAccounts(ctx context.Context, email string) ([]db.FindPasswordResetAccountsRow, error) {
	found, err := w.FindInviteeAccounts(ctx, email)
	out := make([]db.FindPasswordResetAccountsRow, 0, len(found))
	for _, f := range found {
		out = append(out, db.FindPasswordResetAccountsRow{ID: f.ID, Email: f.Email})
	}
	return out, err
}
func (w *InviteWorld) SupersedePasswordResetTokens(_ context.Context, id uuid.UUID) error {
	w.ResetSuperseded = append(w.ResetSuperseded, id)
	return nil
}
func (w *InviteWorld) InsertPasswordResetToken(_ context.Context, a db.InsertPasswordResetTokenParams) error {
	w.ResetTokens = append(w.ResetTokens, a)
	return nil
}
func (w *InviteWorld) SetPortalMachineOwner(_ context.Context, a db.SetPortalMachineOwnerParams) (int64, error) {
	w.Owner = a.OwnerID.Bytes
	return 1, nil
}

// PortalAddressIsOnMachine answers as the query does: the address names the owner or a member,
// ignoring case.
func (w *InviteWorld) PortalAddressIsOnMachine(_ context.Context, a db.PortalAddressIsOnMachineParams) (bool, error) {
	for _, u := range w.Users {
		_, member := w.Members[u.ID]
		if strings.EqualFold(u.Email, a.Email) && (member || u.ID == w.Owner) {
			return true, nil
		}
	}
	return false, nil
}
func (w *InviteWorld) AddPortalMachineMember(_ context.Context, a db.AddPortalMachineMemberParams) (int64, error) {
	if _, ok := w.Members[a.UserID]; ok {
		return 0, nil
	}
	w.Members[a.UserID] = a.Permissions
	return 1, nil
}
