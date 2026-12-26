package portal

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/auth"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// The password-reset link of a portal customer (migrations/000187): a random token of its own
// purpose, stored as its hash only, that works once, for ResetLinkTTL, while its account is a
// customer account at the auth epoch it was issued at (queries/portal_accounts.sql). A new link
// spends the account's earlier ones.

// ResetLinkTTL is how long a reset link works.
const ResetLinkTTL = 24 * time.Hour

// MaxResetLinksPerHour bounds the reset mails one account is sent in an hour by staff, and
// apart from those the ones its own requests send, so nobody floods a customer's mailbox and an
// anonymous flood of requests cannot keep staff from sending one.
const MaxResetLinksPerHour = 5

var (
	// ErrResetPending: the account has not set its first password; its invite is its link.
	ErrResetPending = errors.New("portal: the account has not set a password yet")
	// ErrResetNotCustomer: the account holds a role, signs in through a directory or single
	// sign-on, is deactivated or holds no place on a machine: the portal resets no such password.
	ErrResetNotCustomer = errors.New("portal: the account is not a portal customer account")
	// ErrResetRateLimited: the account was sent MaxResetLinksPerHour links of the kind in the last hour.
	ErrResetRateLimited = errors.New("portal: too many password reset links in the last hour")
)

// ResetTx is what issuing a link runs inside the caller's transaction.
type ResetTx interface {
	GetPasswordResetAccount(ctx context.Context, id uuid.UUID) (db.GetPasswordResetAccountRow, error)
	CountPasswordResetLinksSince(ctx context.Context, arg db.CountPasswordResetLinksSinceParams) (int64, error)
	SupersedePasswordResetTokens(ctx context.Context, userID uuid.UUID) error
	InsertPasswordResetToken(ctx context.Context, arg db.InsertPasswordResetTokenParams) error
}

// ResetLink is an issued link, for its one mail. The token is in no log, row or answer.
type ResetLink struct {
	UserID  uuid.UUID
	Email   string
	Expires time.Time
	token   string
}

// IssueReset, inside the caller's transaction, locks the account, checks that it is a customer
// account with a password and under the hourly cap, spends its earlier reset links and stores a
// new one at the account's epoch. createdBy is the staff member who sent it; none for a request of
// the person's own.
func IssueReset(ctx context.Context, tx ResetTx, userID uuid.UUID, createdBy pgtype.UUID, now time.Time) (ResetLink, error) {
	acct, err := tx.GetPasswordResetAccount(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ResetLink{}, ErrResetNotCustomer
	}
	if err != nil {
		return ResetLink{}, fmt.Errorf("read account: %w", err)
	}
	if !acct.Customer {
		return ResetLink{}, ErrResetNotCustomer
	}
	if acct.Pending {
		return ResetLink{}, ErrResetPending
	}
	sent, err := tx.CountPasswordResetLinksSince(ctx, db.CountPasswordResetLinksSinceParams{UserID: userID, ByStaff: createdBy.Valid})
	if err != nil {
		return ResetLink{}, fmt.Errorf("count reset links: %w", err)
	}
	if sent >= MaxResetLinksPerHour {
		return ResetLink{}, ErrResetRateLimited
	}
	if err := tx.SupersedePasswordResetTokens(ctx, userID); err != nil {
		return ResetLink{}, fmt.Errorf("replace reset links: %w", err)
	}
	token, err := auth.GenerateRandomString(32)
	if err != nil {
		return ResetLink{}, fmt.Errorf("token not generated: %w", err)
	}
	link := ResetLink{UserID: userID, Email: acct.Email, Expires: now.Add(ResetLinkTTL), token: token}
	if err := tx.InsertPasswordResetToken(ctx, db.InsertPasswordResetTokenParams{
		UserID: userID, TokenHash: auth.HashToken(token), ExpiresAt: link.Expires, CreatedBy: createdBy, AuthEpoch: acct.AuthEpoch,
	}); err != nil {
		return ResetLink{}, fmt.Errorf("store reset link: %w", err)
	}
	return link, nil
}

// MailReset sends the link's mail through the portal's channel: sent, or failed (logged by the
// account's id, never with the address or the link).
func MailReset(ctx context.Context, cfg ConfigQuerier, mailer Mailer, link ResetLink) MailOutcome {
	settings, err := LoadSettings(ctx, cfg)
	if err == nil && settings.PublicURL == "" {
		err = ErrInvitesNotSetUp
	}
	var msg Message
	if err == nil {
		msg, err = RenderReset(ProviderName(ctx, cfg), settings.PublicURL+"/reset#token="+link.token, link.Expires)
	}
	if err == nil {
		err = mailer.Send(ctx, link.Email, msg)
	}
	if err != nil {
		slog.Warn("portal password reset email failed", "user_id", link.UserID, "error", err)
		return MailFailed
	}
	return MailSent
}
