package auth

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgerrcode"
	"github.com/jackc/pgx/v5/pgconn"

	db "github.com/bigjakk/nexara/internal/db/generated"
)

// ErrEmailTaken is a change to an address another account holds, in any case.
var ErrEmailTaken = errors.New("another account has this email address")

// LockEmailChange takes, in the caller's READ COMMITTED transaction, what a change of
// userID's address needs before anything is read: the address's lock (the key a portal
// invite takes, so an invite of it and this change see each other), then the account's
// row, which holds off a role or a portal place given to the account until the end.
func LockEmailChange(ctx context.Context, q *db.Queries, userID uuid.UUID, email string) error {
	if err := q.LockPortalInviter(ctx, "address:"+strings.ToLower(email)); err != nil {
		return fmt.Errorf("locking the address: %w", err)
	}
	if _, err := q.LockUserForDelete(ctx, userID); err != nil { // SELECT ... FOR UPDATE
		return fmt.Errorf("locking the account: %w", err)
	}
	return nil
}

// ApplyEmailChange writes the address of a local account locked by LockEmailChange,
// spends every unused set-password and reset link of the account (they went to the old
// address) and ends every session, all in the caller's transaction. It returns the ids of
// the sessions that were live, for their Redis rows. The password and 2FA stay.
func ApplyEmailChange(ctx context.Context, q *db.Queries, userID uuid.UUID, email string) ([]uuid.UUID, error) {
	n, err := q.SetLocalUserEmail(ctx, db.SetLocalUserEmailParams{ID: userID, Email: email})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == pgerrcode.UniqueViolation || err == nil && n == 0 {
		return nil, ErrEmailTaken
	}
	if err != nil {
		return nil, fmt.Errorf("writing the address: %w", err)
	}
	// After the row lock, so a link committed by whoever held it is spent too.
	if err := q.SupersedePendingSetupTokens(ctx, userID); err != nil {
		return nil, fmt.Errorf("spending the account's links: %w", err)
	}
	return RevokeAllUserSessionsIn(ctx, q, userID)
}
