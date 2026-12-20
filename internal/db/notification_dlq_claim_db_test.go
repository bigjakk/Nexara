package db

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	gen "github.com/bigjakk/nexara/internal/db/generated"
)

// One replay at a time claims a dead letter; one left "retrying" over 5
// minutes (its replay died) can be claimed again, a settled one never.
// Not parallel: it writes to the shared schema. Skipped without NEXARA_TEST_DB_URL.
func TestClaimNotificationDLQForReplay(t *testing.T) {
	env := setupMigration(t)
	defer env.Cleanup()
	ctx, pool := env.Ctx, env.Pool
	migrateUp(t, env.Migrate)
	q := gen.New(pool)

	rows := []struct {
		state  string
		age    time.Duration
		claims []int64
	}{
		{"pending", 0, []int64{1, 0}},
		{"rate_limited", 0, []int64{1, 0}},
		{"retrying", 6 * time.Minute, []int64{1, 0}},
		{"retrying", time.Minute, []int64{0}},
		{"resolved", time.Hour, []int64{0}},
		{"dismissed", time.Hour, []int64{0}},
	}
	id := func(i int) uuid.UUID { return uuid.MustParse(fmt.Sprintf("06770000-0000-4000-8000-%012d", i)) }
	purge := func() {
		pctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = pool.Exec(pctx, `DELETE FROM notification_dlq WHERE id::text LIKE '06770000-0000-4000-8000-%'`)
	}
	purge()
	defer purge() // A defer, not t.Cleanup: the pool must still be open (see setupMigration).
	for i, r := range rows {
		if _, err := pool.Exec(ctx, `INSERT INTO notification_dlq (id, channel_type, state, updated_at)
			VALUES ($1, 'webhook', $2, now() - $3::interval)`, id(i), r.state, fmt.Sprintf("%d seconds", int(r.age.Seconds()))); err != nil {
			t.Fatalf("seed %s: %v", r.state, err)
		}
		for n, want := range r.claims {
			if got, err := q.ClaimNotificationDLQForReplay(ctx, id(i)); err != nil || got != want {
				t.Errorf("%s aged %s, claim %d: claimed %d (%v), want %d", r.state, r.age, n+1, got, err, want)
			}
		}
	}
}
