package handlers

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	db "github.com/bigjakk/nexara/internal/db/generated"
)

// targetUser is the account an audit entry was about, when that is not the one who
// made it: whom a machine was shared with, whose 2FA was reset. Both are "" when the
// entry names nobody else, the account is gone, or the reader may not view users.
type targetUser struct {
	id uuid.UUID // from the details as the caller may read them; attachTargetUsers looks it up

	TargetUserEmail       string `json:"target_user_email,omitempty"`
	TargetUserDisplayName string `json:"target_user_display_name,omitempty"`
}

// targetUserID is the account id an entry's details hold for the person it was about,
// or uuid.Nil: none, the actor themself, or a value that is no account id (a Proxmox
// "user_id" is a name). The keys are the writers' own.
func targetUserID(actor pgtype.UUID, details string) uuid.UUID {
	var d struct {
		Target  any `json:"target_user_id"`
		Invitee any `json:"invitee_id"`
		User    any `json:"user_id"`
		Owner   any `json:"key_owner_id"`
	}
	if json.Unmarshal([]byte(details), &d) != nil {
		return uuid.Nil
	}
	for _, v := range []any{d.Target, d.Invitee, d.User, d.Owner} {
		if s, ok := v.(string); ok {
			if id, err := uuid.Parse(s); err == nil && (!actor.Valid || id != uuid.UUID(actor.Bytes)) {
				return id
			}
		}
	}
	return uuid.Nil
}

// attachTargetUsers names the account each of a page's entries was about, with one
// read for the page. Without it an entry says who shared a machine and only an id for
// whom. Only for a caller who may view users: the built-in Operator reads the audit log
// and no accounts, and the writers keep the address out of the details for that. The
// names are an aid: a check or a read that fails is logged and the page goes out
// without them.
func attachTargetUsers[E any](ctx context.Context, c fiber.Ctx, q *db.Queries, page []E, of func(*E) *targetUser) {
	var ids []uuid.UUID
	for i := range page {
		if t := of(&page[i]); t.id != uuid.Nil {
			ids = append(ids, t.id)
		}
	}
	if len(ids) == 0 {
		return
	}
	mayViewUsers, err := hasGlobalPerm(c, "view", "user")
	var users []db.ListUserNamesRow
	if err == nil && mayViewUsers {
		users, err = q.ListUserNames(ctx, ids)
	}
	if err != nil {
		slog.Warn("audit entries: the accounts they name could not be read; the page shows none", "error", err)
		return
	}
	names := make(map[uuid.UUID]db.ListUserNamesRow, len(users))
	for _, u := range users {
		names[u.ID] = u
	}
	for i := range page {
		t := of(&page[i])
		t.TargetUserEmail, t.TargetUserDisplayName = names[t.id].Email, names[t.id].DisplayName
	}
}

func auditTarget(e *auditLogResponse) *targetUser { return &e.targetUser }
