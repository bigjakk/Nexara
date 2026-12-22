package portal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/mail"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/bigjakk/nexara/internal/audit"
	"github.com/bigjakk/nexara/internal/auth"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// The invite caps (PORTAL-PLAN.md §1, item 8).
const (
	MaxInvitesPerHourMember = 20
	MaxInvitesPerHourStaff  = 200
	// MaxInvitesPerHourMachine bounds all non-staff invites on one machine, so a few dummy members
	// cycling one slot cannot make the install mail an outsider without limit.
	MaxInvitesPerHourMachine = 20
	// The daily caps, for non-staff inviters only, on top of the hourly ones: a day's invites per
	// inviter and per machine, and the mails one address is sent in a day install-wide (staff's
	// included in the count), so nobody can use the install to mail an outsider repeatedly.
	MaxInvitesPerDayMember  = 50
	MaxInvitesPerDayMachine = 50
	MaxInvitesPerDayAddress = 3
)

var (
	// ErrInviteRateLimited: an hourly or daily cap is used up. One answer for every cap.
	ErrInviteRateLimited = errors.New("portal: too many invites in the last hour")
	// ErrTooManyPeople: the machine already has the most people it can.
	ErrTooManyPeople = errors.New("portal: the machine has the most people it can have")
	// ErrInvalidInvite: the address, role or permissions cannot be invited. It
	// never says whether an account holds the address.
	ErrInvalidInvite = errors.New("portal: invalid invite")
	// ErrInviteeChanged is a resend whose address no longer names the person.
	ErrInviteeChanged = errors.New("portal: the person's address changed")
)

// InviteRole is the part a person is invited into.
type InviteRole string

// The two roles of an invite.
const (
	RoleOwner  InviteRole = "owner"
	RoleMember InviteRole = "member"
)

// MailOutcome is what became of the email.
type MailOutcome string

// The three outcomes: sent, tried and failed, or not attempted because mail
// is not set up and the account already existed with a password.
const (
	MailSent    MailOutcome = "sent"
	MailFailed  MailOutcome = "failed"
	MailSkipped MailOutcome = "skipped"
)

// InviteRequest is one invite. InviterIsStaff lifts the hourly cap to the
// staff one and lets staff learn that mail is not set up for an address that
// already has an account.
type InviteRequest struct {
	InviterID      uuid.UUID
	InviterIsStaff bool
	MachineID      uuid.UUID
	Email          string
	Role           InviteRole
	Permissions    []Permission // a member's; ignored for an owner (who holds every one)

	// What a non-staff inviter holds on the machine (Access.Effective and IsOwner):
	// they may grant only what they hold. Ignored for staff.
	InviterIsOwner     bool
	InviterPermissions []Permission

	// InviteeID, set by a resend, is the account the address must still name: its address
	// can change while the request runs, and the old one must then get nothing.
	InviteeID uuid.UUID
}

// InviteResult is the same whether the address already had an account or not.
type InviteResult struct {
	UserID uuid.UUID
	Mail   MailOutcome
}

// InviteTx is the queries an invite runs inside its one transaction.
type InviteTx interface {
	audit.Inserter
	LockPortalInviter(ctx context.Context, inviter string) error
	CountPortalInvitesSince(ctx context.Context, arg db.CountPortalInvitesSinceParams) (int64, error)
	CountPortalMachineInvitesSince(ctx context.Context, arg db.CountPortalMachineInvitesSinceParams) (int64, error)
	CountPortalAddressInvitesSince(ctx context.Context, arg db.CountPortalAddressInvitesSinceParams) (int64, error)
	GetPortalMachineForInvite(ctx context.Context, machineID uuid.UUID) (db.GetPortalMachineForInviteRow, error)
	CountPortalMachineMembers(ctx context.Context, machineID uuid.UUID) (int64, error)
	FindInviteeAccounts(ctx context.Context, email string) ([]db.FindInviteeAccountsRow, error)
	CreateUser(ctx context.Context, arg db.CreateUserParams) (db.User, error)
	GetUserByID(ctx context.Context, id uuid.UUID) (db.User, error)
	SupersedePendingSetupTokens(ctx context.Context, userID uuid.UUID) error
	InsertAccountSetupToken(ctx context.Context, arg db.InsertAccountSetupTokenParams) error
	SetPortalMachineOwner(ctx context.Context, arg db.SetPortalMachineOwnerParams) (int64, error)
	AddPortalMachineMember(ctx context.Context, arg db.AddPortalMachineMemberParams) (int64, error)
}

// InviteDeps is what Invite needs. Begin runs fn in one transaction and
// commits when it returns nil.
type InviteDeps struct {
	Config ConfigQuerier
	Begin  func(ctx context.Context, fn func(InviteTx) error) error
	Mailer Mailer
	Events audit.Publisher // may be nil
	Now    func() time.Time
}

// PoolInviteDeps wires Invite to the database pool.
func PoolInviteDeps(pool *pgxpool.Pool, q *db.Queries, mailer Mailer, events audit.Publisher) InviteDeps {
	return InviteDeps{
		Config: q,
		Begin: func(ctx context.Context, fn func(InviteTx) error) (err error) {
			tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
			if err != nil {
				return fmt.Errorf("begin invite: %w", err)
			}
			defer func() {
				rbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
				defer cancel()
				if rbErr := tx.Rollback(rbCtx); rbErr != nil && !errors.Is(rbErr, pgx.ErrTxClosed) {
					slog.Warn("portal invite: rollback failed", "error", rbErr)
				}
			}()
			if err := fn(q.WithTx(tx)); err != nil {
				return err
			}
			if err := tx.Commit(ctx); err != nil {
				return fmt.Errorf("commit invite: %w", err)
			}
			return nil
		},
		Mailer: mailer,
		Events: events,
	}
}

// addressChars keeps an invited address to one plain mailbox: no quoting,
// comments, lists or whitespace that could reach a header or an SMTP command.
var addressChars = regexp.MustCompile(`^[^\s"<>,;:\\()\[\]@]+@[^\s"<>,;:\\()\[\]@]+$`)

// ParseInviteAddress validates an address typed into an invite form. Plain ASCII only: a
// lookalike of another address (a Cyrillic "а" for a Latin "a") would read the same in a people
// list. An internationalised domain is typed in its xn-- form.
func ParseInviteAddress(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > 254 || !addressChars.MatchString(s) || strings.ContainsFunc(s, func(r rune) bool { return r > unicode.MaxASCII }) {
		return "", fmt.Errorf("%w: not a plain email address", ErrInvalidInvite)
	}
	if a, err := mail.ParseAddress(s); err != nil || a.Address != s || a.Name != "" {
		return "", fmt.Errorf("%w: not a plain email address", ErrInvalidInvite)
	}
	return s, nil
}

// Invite gives a person a part in a machine. In one transaction it finds the
// account the address names (ignoring case) or creates a local one with no
// role and no password, issues a set-password link when the account has no
// password, and sets the owner or adds the member; after the commit it sends
// the email. The result never says whether the account existed.
//
// A machine's owner change (removing the old owner's people) and the
// authority to invite are the caller's: this only does the invite.
func Invite(ctx context.Context, deps InviteDeps, req InviteRequest) (InviteResult, error) {
	email, err := ParseInviteAddress(req.Email)
	if err != nil {
		return InviteResult{}, err
	}
	var perms []Permission
	switch req.Role {
	case RoleOwner:
		// Only staff hand a machine over; a member's invite never makes an owner.
		if !req.InviterIsStaff {
			return InviteResult{}, ErrForbidden
		}
	case RoleMember:
		if perms, err = Normalize(req.Permissions); err != nil {
			return InviteResult{}, fmt.Errorf("%w: %w", ErrInvalidInvite, err)
		}
		// Nobody grants a permission they do not hold (invariant 4).
		if !req.InviterIsStaff && !MayGrant(req.InviterIsOwner, req.InviterPermissions, perms) {
			return InviteResult{}, ErrForbidden
		}
	default:
		return InviteResult{}, fmt.Errorf("%w: unknown role", ErrInvalidInvite)
	}
	now := time.Now
	if deps.Now != nil {
		now = deps.Now
	}

	settings, err := LoadSettings(ctx, deps.Config)
	if err != nil {
		return InviteResult{}, err
	}
	ready, err := CheckReady(ctx, deps.Config, settings)
	if err != nil {
		return InviteResult{}, err
	}
	// A portal user is told the same thing for every address, so the answer
	// cannot show which ones have an account: they need invites set up always.
	// Staff may learn it (they can already list the accounts).
	if !req.InviterIsStaff && !ready.Invites() {
		return InviteResult{}, ErrInvitesNotSetUp
	}

	var (
		res       InviteResult
		token     string
		expires   time.Time
		sendTo    string
		guestName string
		inviter   string
		needsMail bool
		inactive  bool   // a deactivated account: added and told, but sent no set-password link
		announce  func() // the invite row's event and syslog copy, once it is committed
	)
	run := func() error {
		token, needsMail, inactive, announce = "", false, false, nil
		return deps.Begin(ctx, func(tx InviteTx) error {
			if err := tx.LockPortalInviter(ctx, req.InviterID.String()); err != nil {
				return fmt.Errorf("lock inviter: %w", err)
			}
			limit := MaxInvitesPerHourMember
			if req.InviterIsStaff {
				limit = MaxInvitesPerHourStaff
			}
			used, err := tx.CountPortalInvitesSince(ctx, db.CountPortalInvitesSinceParams{UserID: req.InviterID, Since: now().Add(-time.Hour)})
			if err != nil {
				return fmt.Errorf("count invites: %w", err)
			}
			if used >= int64(limit) {
				return ErrInviteRateLimited
			}
			if !req.InviterIsStaff {
				day, err := tx.CountPortalInvitesSince(ctx, db.CountPortalInvitesSinceParams{UserID: req.InviterID, Since: now().Add(-24 * time.Hour)})
				if err != nil {
					return fmt.Errorf("count daily invites: %w", err)
				}
				if day >= MaxInvitesPerDayMember {
					return ErrInviteRateLimited
				}
			}
			m, err := tx.GetPortalMachineForInvite(ctx, req.MachineID)
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNoAccess
			}
			if err != nil {
				return fmt.Errorf("read machine: %w", err)
			}
			guestName = m.DisplayName
			if !req.InviterIsStaff {
				onMachine, err := tx.CountPortalMachineInvitesSince(ctx, db.CountPortalMachineInvitesSinceParams{MachineID: req.MachineID.String(), Since: now().Add(-time.Hour)})
				if err != nil {
					return fmt.Errorf("count machine invites: %w", err)
				}
				if onMachine >= MaxInvitesPerHourMachine {
					return ErrInviteRateLimited
				}
				onMachineDay, err := tx.CountPortalMachineInvitesSince(ctx, db.CountPortalMachineInvitesSinceParams{MachineID: req.MachineID.String(), Since: now().Add(-24 * time.Hour)})
				if err != nil {
					return fmt.Errorf("count daily machine invites: %w", err)
				}
				if onMachineDay >= MaxInvitesPerDayMachine {
					return ErrInviteRateLimited
				}
			}
			// One lock per normalised address (after the inviter's, always in that order), so
			// two invites of one address cannot both read the count below the cap, and a change
			// of an account's address (auth.LockEmailChange) is seen or sees this invite.
			if err := tx.LockPortalInviter(ctx, "address:"+strings.ToLower(email)); err != nil {
				return fmt.Errorf("lock address: %w", err)
			}
			if !req.InviterIsStaff {
				toAddress, err := tx.CountPortalAddressInvitesSince(ctx, db.CountPortalAddressInvitesSinceParams{Email: email, Since: now().Add(-24 * time.Hour)})
				if err != nil {
					return fmt.Errorf("count address invites: %w", err)
				}
				if toAddress >= MaxInvitesPerDayAddress {
					return ErrInviteRateLimited
				}
			}

			found, err := tx.FindInviteeAccounts(ctx, email)
			if err != nil {
				return fmt.Errorf("find account: %w", err)
			}
			if req.InviteeID != uuid.Nil && (len(found) == 0 || found[0].ID != req.InviteeID) {
				return ErrInviteeChanged
			}
			needsLink := false
			switch {
			case len(found) == 0:
				u, err := tx.CreateUser(ctx, db.CreateUserParams{
					Email: email, PasswordHash: "", DisplayName: email, IsActive: true, Role: "user",
				})
				if err != nil {
					return fmt.Errorf("create account: %w", err)
				}
				res.UserID, sendTo, needsLink = u.ID, u.Email, true
			case len(found) > 0 && (found[0].ID == auth.SystemUserID || !found[0].IsActive && req.InviterIsStaff):
				// The system account is never given access or a link; nor does staff give a
				// deactivated one any. A member's invite of a deactivated account goes through
				// like any other (it cannot sign in), so the answer never shows the account.
				return fmt.Errorf("%w: not a usable address", ErrInvalidInvite)
			case len(found) > 1 && found[0].Email != email:
				// Two accounts differ from the typed address only by case:
				// neither is the one meant.
				return fmt.Errorf("%w: not a usable address", ErrInvalidInvite)
			default:
				res.UserID, sendTo = found[0].ID, found[0].Email
				// A deactivated account (only a member's invite gets here) is added and mailed
				// like any other, so neither the answer nor its timing shows it; it gets no
				// set-password link, as it could not use one.
				inactive = !found[0].IsActive
				needsLink = found[0].Pending && found[0].AuthSource == "local" && !inactive
			}
			if needsLink && !ready.Invites() {
				return ErrInvitesNotSetUp
			}

			if needsLink {
				if err := tx.SupersedePendingSetupTokens(ctx, res.UserID); err != nil {
					return fmt.Errorf("replace links: %w", err)
				}
				if token, err = auth.GenerateRandomString(32); err != nil {
					return fmt.Errorf("generate token: %w", err)
				}
				expires = now().Add(time.Duration(settings.Defaults.InviteDays) * 24 * time.Hour)
				if err := tx.InsertAccountSetupToken(ctx, db.InsertAccountSetupTokenParams{
					UserID: res.UserID, TokenHash: auth.HashToken(token), ExpiresAt: expires,
					CreatedBy: pgtype.UUID{Bytes: req.InviterID, Valid: true},
				}); err != nil {
					return fmt.Errorf("store link: %w", err)
				}
			}

			switch req.Role {
			case RoleOwner:
				n, err := tx.SetPortalMachineOwner(ctx, db.SetPortalMachineOwnerParams{ID: req.MachineID, OwnerID: pgtype.UUID{Bytes: res.UserID, Valid: true}})
				if err != nil {
					return fmt.Errorf("set owner: %w", err)
				}
				if n == 0 {
					return ErrNoAccess
				}
			case RoleMember:
				// The owner holds every permission already.
				if !m.OwnerID.Valid || uuid.UUID(m.OwnerID.Bytes) != res.UserID {
					stored := make([]string, len(perms))
					for i, p := range perms {
						stored[i] = string(p)
					}
					added, err := tx.AddPortalMachineMember(ctx, db.AddPortalMachineMemberParams{
						MachineID: req.MachineID, UserID: res.UserID, Permissions: stored,
						AddedBy: pgtype.UUID{Bytes: req.InviterID, Valid: true},
					})
					if err != nil {
						return fmt.Errorf("add member: %w", err)
					}
					// Only a row this call added can pass the limit: someone already there
					// (a resend, an invite at the limit) is a no-op, even when staff
					// lowered the limit below the head count.
					if added > 0 {
						people, err := tx.CountPortalMachineMembers(ctx, req.MachineID)
						if err != nil {
							return fmt.Errorf("count people: %w", err)
						}
						if people > int64(m.PeopleLimit) {
							return ErrTooManyPeople
						}
					}
				}
			}

			if !req.InviterIsStaff {
				u, err := tx.GetUserByID(ctx, req.InviterID)
				if err != nil {
					return fmt.Errorf("read inviter: %w", err)
				}
				inviter = u.Email
			}
			needsMail = needsLink || ready.Invites()

			// Never the address invited or the token: the row says only which
			// machine, in what part and the account's id (the per-address cap counts by it).
			details := map[string]any{"machine_id": req.MachineID.String(), "vmid": m.Vmid, "role": string(req.Role), "invitee_id": res.UserID.String()}
			if !req.InviterIsStaff {
				details["via"] = "portal"
			}
			raw, _ := json.Marshal(details)
			// The row goes in with the transaction (the hourly cap counts it); the
			// event and syslog copy wait for the commit, so a rollback announces nothing.
			ann, err := audit.WriteDeferred(ctx, tx, deps.Events, db.InsertAuditLogParams{
				ClusterID: pgtype.UUID{Bytes: m.ClusterID, Valid: true}, UserID: pgtype.UUID{Bytes: req.InviterID, Valid: true},
				ResourceType: "portal_machine", ResourceID: req.MachineID.String(), Action: "portal_invite", Details: raw,
			})
			if err != nil {
				return fmt.Errorf("audit invite: %w", err)
			}
			announce = ann
			return nil
		})
	}
	// The second try finds the account the first made.
	err = run()
	var pgErr *pgconn.PgError
	// A concurrent invite of the same new address can lose the unique index (23505); two people
	// inviting each other's addresses can deadlock (40P01), and Postgres aborts one. Both retry,
	// the deadlock a bounded few times.
	for tries := 0; errors.As(err, &pgErr) && (pgErr.Code == "23505" && tries == 0 || pgErr.Code == "40P01" && tries < 3); tries++ {
		err = run()
	}
	if err != nil {
		return InviteResult{}, err
	}
	if announce != nil {
		announce()
	}

	if !needsMail {
		res.Mail = MailSkipped
		return res, nil
	}
	m := InviteMail{
		Provider: ProviderName(ctx, deps.Config), Machine: DisplayName(guestName), InvitedBy: inviter,
		SignInURL: settings.PublicURL, ExpiresAt: expires,
	}
	if token != "" {
		m.SetupURL = settings.PublicURL + "/setup#token=" + token
	}
	msg, err := RenderInvite(m)
	if err == nil {
		err = deps.Mailer.Send(ctx, sendTo, msg)
	}
	if err != nil {
		// The error can name the mail server or the address; it never holds the link.
		slog.Warn("portal invite email failed", "user_id", res.UserID, "error", err)
		res.Mail = MailFailed
		return res, nil
	}
	res.Mail = MailSent
	return res, nil
}
