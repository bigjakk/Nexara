package portal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/audit"
	"github.com/bigjakk/nexara/internal/auth"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// ResetRequestTx is what a person's own request for a reset link runs inside its transaction.
type ResetRequestTx interface {
	ResetTx
	audit.Inserter
	FindPasswordResetAccounts(ctx context.Context, email string) ([]db.FindPasswordResetAccountsRow, error)
	CountPasswordResetRequests(ctx context.Context, userID uuid.UUID) (db.CountPasswordResetRequestsRow, error)
}

// MaxResetRequestsPerDay bounds a day's requests one account is acted on for, beside the hour's
// MaxResetLinksPerHour, so nobody makes the install mail a customer all day.
const MaxResetRequestsPerDay = 10

// ResetRequestDeps is what RequestReset needs. Begin runs fn in one transaction and commits when
// it returns nil.
type ResetRequestDeps struct {
	Config ConfigQuerier
	Begin  func(ctx context.Context, fn func(ResetRequestTx) error) error
	Events audit.Publisher // may be nil
}

// RequestReset acts on a person's own request for a reset link, after its answer has gone: the
// answer is the same for every address, so nothing here reaches the requester. Only a customer
// account the address names (the rule of FindInviteeAccounts) is sent a link, and only while the
// portal is on and can send mail. A request that names an account is audited under it as
// password_reset_requested, with the requester's address and whether a link was issued; one that
// names none writes nothing, so no row holds an address that has no account. An account takes
// MaxResetLinksPerHour such requests an hour and MaxResetRequestsPerDay a day: past that, one is
// neither acted on nor audited. It returns the link issued, for the caller to mail (MailReset), and
// the audit row's announcement (nil when none), for the caller to run, both once whatever bounds the
// requests in flight is let go: their time must not hold back another request.
func RequestReset(ctx context.Context, deps ResetRequestDeps, email, ip string) (link ResetLink, issued bool, announce func()) {
	settings, err := LoadSettings(ctx, deps.Config)
	if err != nil {
		slog.Warn("password reset request: the portal settings could not be read", "error", err)
		return ResetLink{}, false, nil
	}
	if !settings.Enabled {
		return ResetLink{}, false, nil
	}
	if ready, err := CheckReady(ctx, deps.Config, settings); err != nil || !ready.Invites() {
		if err != nil {
			slog.Warn("password reset request: the mail channel could not be read", "error", err)
		}
		return ResetLink{}, false, nil
	}
	err = deps.Begin(ctx, func(tx ResetRequestTx) error {
		link, announce = ResetLink{}, nil
		found, err := tx.FindPasswordResetAccounts(ctx, email)
		if err != nil {
			return fmt.Errorf("find account: %w", err)
		}
		// None, the system account, or two that differ from the address only by case: no account.
		if len(found) == 0 || found[0].ID == auth.SystemUserID || len(found) > 1 && found[0].Email != email {
			return nil
		}
		id := found[0].ID
		// Locked by FindPasswordResetAccounts, so two requests cannot both read the counts under the bound.
		if n, err := tx.CountPasswordResetRequests(ctx, id); err != nil {
			return fmt.Errorf("count requests: %w", err)
		} else if n.LastHour >= MaxResetLinksPerHour || n.LastDay >= MaxResetRequestsPerDay {
			return nil
		}
		outcome := "issued"
		switch l, err := IssueReset(ctx, tx, id, pgtype.UUID{}, time.Now()); {
		case errors.Is(err, ErrResetRateLimited):
			return nil
		case errors.Is(err, ErrResetPending), errors.Is(err, ErrResetNotCustomer):
			outcome = "not_eligible"
		case err != nil:
			return err
		default:
			link = l
		}
		raw, _ := json.Marshal(map[string]string{"ip": ip, "outcome": outcome})
		announce, err = audit.WriteDeferred(ctx, tx, deps.Events, db.InsertAuditLogParams{
			UserID: pgtype.UUID{Bytes: id, Valid: true}, ResourceType: "auth", ResourceID: id.String(),
			Action: "password_reset_requested", Details: raw,
		})
		return err
	})
	if err != nil {
		slog.Warn("password reset request failed", "error", err)
		return ResetLink{}, false, nil
	}
	return link, link.UserID != uuid.Nil, announce
}
