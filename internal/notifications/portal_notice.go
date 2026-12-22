package notifications

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	db "github.com/bigjakk/nexara/internal/db/generated"
)

const portalDedupPrefix = "nexara-portal-"

// PortalDedupKey names one portal notice: a machine, a kind and the time of the flag it tells of.
func PortalDedupKey(machine uuid.UUID, kind string, flag time.Time) string {
	return portalDedupPrefix + machine.String() + "-" + kind + "-" + strconv.FormatInt(flag.UnixNano(), 10)
}

func parsePortalDedupKey(key string) (machine uuid.UUID, flag time.Time, ok bool) {
	rest, found := strings.CutPrefix(key, portalDedupPrefix)
	if !found || len(rest) < 36 {
		return uuid.Nil, time.Time{}, false
	}
	machine, err := uuid.Parse(rest[:36])
	nanos, nerr := strconv.ParseInt(rest[strings.LastIndexByte(rest, '-')+1:], 10, 64)
	if err != nil || nerr != nil {
		return uuid.Nil, time.Time{}, false
	}
	return machine, time.Unix(0, nanos).UTC(), true
}

// PortalNoticeStore is what a sent portal notice writes; *db.Queries satisfies it.
type PortalNoticeStore interface {
	MarkPortalRestoreNotified(ctx context.Context, arg db.MarkPortalRestoreNotifiedParams) (int64, error)
	MarkPortalReviewNotified(ctx context.Context, arg db.MarkPortalReviewNotifiedParams) (int64, error)
	ResolveNotificationDLQByDedupKey(ctx context.Context, dedupKey string) (int64, error)
}

// SettlePortalNotice records that a portal notice went out, from the engine or a replay: the
// machine is told, if it still carries that flag, and the notice's open dead letters are closed.
// told reports the former. A payload that is no portal notice does nothing.
func SettlePortalNotice(ctx context.Context, q PortalNoticeStore, p AlertPayload) (told bool, err error) {
	if p.Metric != MetricPortalRestoreAttention && p.Metric != MetricPortalMachineReview {
		return false, nil
	}
	machine, flag, ok := parsePortalDedupKey(p.DedupKey)
	if !ok {
		return false, nil
	}
	var n int64
	if p.Metric == MetricPortalRestoreAttention {
		n, err = q.MarkPortalRestoreNotified(ctx, db.MarkPortalRestoreNotifiedParams{ID: machine, FlagAt: flag})
	} else {
		n, err = q.MarkPortalReviewNotified(ctx, db.MarkPortalReviewNotifiedParams{ID: machine, FlagAt: flag})
	}
	if err != nil {
		return false, fmt.Errorf("mark portal machine told: %w", err)
	}
	if _, err := q.ResolveNotificationDLQByDedupKey(ctx, p.DedupKey); err != nil {
		return n > 0, fmt.Errorf("close portal notice dead letters: %w", err)
	}
	return n > 0, nil
}
