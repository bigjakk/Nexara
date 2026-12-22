package db

import (
	"testing"
	"time"

	"github.com/google/uuid"

	gen "github.com/bigjakk/nexara/internal/db/generated"
)

// The staff notice queries against a real database: which machines are due (never told, or a flag
// other than the one told), the compare-and-set of a mark, and the newest backup row of the tenure.
// Skipped without NEXARA_TEST_DB_URL.
func TestPortalNoticeQueries(t *testing.T) {
	env := setupMigration(t)
	defer env.Cleanup()
	migrateUp(t, env.Migrate)
	ctx, pool, q := env.Ctx, env.Pool, gen.New(env.Pool)

	cluster := uuid.MustParse("18800000-0000-4000-8000-0000000000c1")
	owner := uuid.MustParse("18800000-0000-4000-8000-000000000001")
	machine := uuid.MustParse("18800000-0000-4000-8000-0000000000a1")
	purge := func() {
		_, _ = pool.Exec(ctx, `DELETE FROM clusters WHERE id = $1`, cluster)
		_, _ = pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, owner)
	}
	purge()
	defer purge()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("exec %q: %v", sql, err)
		}
	}
	exec(`INSERT INTO users (id, email, password_hash) VALUES ($1, 'portal-notices@example.com', '')`, owner)
	exec(`INSERT INTO clusters (id, name, api_url, token_id, token_secret_encrypted)
	      VALUES ($1, 'portal-notices-test', 'https://invalid.local', 'tok', 'enc')`, cluster)
	exec(`INSERT INTO portal_machines (id, cluster_id, vmid, guest_type, pve_uid, guest_first_seen, owner_id)
	      VALUES ($1, $2, 100, 'qemu', 'uid', now(), $3)`, machine, cluster, owner)

	due := func() (row gen.ListPortalNoticesDueRow, ok bool) {
		t.Helper()
		rows, err := q.ListPortalNoticesDue(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rows {
			if r.ID == machine {
				return r, true
			}
		}
		return gen.ListPortalNoticesDueRow{}, false
	}
	mark := func(flag time.Time) int64 {
		t.Helper()
		n, err := q.MarkPortalRestoreNotified(ctx, gen.MarkPortalRestoreNotifiedParams{ID: machine, FlagAt: flag})
		if err != nil {
			t.Fatal(err)
		}
		return n
	}

	if _, ok := due(); ok {
		t.Fatal("an unflagged machine is due")
	}
	exec(`UPDATE portal_machines SET restore_attention_at = now() - interval '1 hour' WHERE id = $1`, machine)
	row, ok := due()
	if !ok || row.RestoreAttentionNotifiedAt.Valid || row.RestoreOutcome != "" {
		t.Fatalf("a flagged machine: due %v %+v", ok, row)
	}
	if n := mark(row.RestoreAttentionAt.Time.Add(time.Second)); n != 0 {
		t.Error("a mark of another flag was taken")
	}
	if n := mark(row.RestoreAttentionAt.Time); n != 1 {
		t.Fatalf("mark = %d", n)
	}
	if _, ok := due(); ok {
		t.Error("a told flag is still due")
	}
	// The mark holds the flag's own time, so any other flag is due, even one dated before the send.
	var same bool
	if err := pool.QueryRow(ctx, `SELECT restore_attention_notified_at = restore_attention_at FROM portal_machines WHERE id = $1`, machine).Scan(&same); err != nil || !same {
		t.Errorf("the mark is not the flag's time: %v %v", same, err)
	}
	exec(`UPDATE portal_machines SET restore_attention_at = restore_attention_at + interval '1 second' WHERE id = $1`, machine)
	if _, ok := due(); !ok {
		t.Error("another flag is not due")
	}

	// A notice that went out closes its open dead letters, and no other notice's.
	for _, l := range [][2]string{{"k1", "pending"}, {"k1", "rate_limited"}, {"k1", "dismissed"}, {"k2", "pending"}} {
		exec(`INSERT INTO notification_dlq (channel_type, channel_name, cluster_id, payload, state, failure_kind)
		      VALUES ('webhook', 'hook01', $1, jsonb_build_object('dedup_key', $2::text), $3, 'send_failed')`, cluster, l[0], l[1])
	}
	defer exec(`DELETE FROM notification_dlq WHERE payload->>'dedup_key' IN ('k1', 'k2')`)
	if n, err := q.ResolveNotificationDLQByDedupKey(ctx, "k1"); err != nil || n != 2 {
		t.Errorf("closed %d %v, want 2", n, err)
	}
	exec(`UPDATE portal_machines SET restore_attention_at = NULL, review_needed_at = now() WHERE id = $1`, machine)
	row, ok = due()
	if !ok {
		t.Fatal("a machine in review is not due")
	}
	if n, err := q.MarkPortalReviewNotified(ctx, gen.MarkPortalReviewNotifiedParams{ID: machine, FlagAt: row.ReviewNeededAt.Time}); err != nil || n != 1 {
		t.Fatalf("review mark = %d %v", n, err)
	}
	if _, ok := due(); ok {
		t.Error("a told review is still due")
	}

	// Each flagged settle dates the flag anew, so a second failure is told too, by its own outcome.
	for _, outcome := range []string{"failed_empty", "failed_locked"} {
		var restore uuid.UUID
		if err := pool.QueryRow(ctx, `INSERT INTO portal_restores (machine_id, backup_id, backup_time, volid, node, state)
		      VALUES ($1, gen_random_uuid(), now(), 'store01:backup/x', 'pve-01', 'finalizing') RETURNING id`, machine).Scan(&restore); err != nil {
			t.Fatal(err)
		}
		if _, err := q.SettlePortalRestoreFlagged(ctx, gen.SettlePortalRestoreFlaggedParams{
			ID: restore, FromState: "finalizing", ToState: "failed", Outcome: outcome}); err != nil {
			t.Fatal(err)
		}
		row, ok := due()
		if !ok || row.RestoreOutcome != outcome || mark(row.RestoreAttentionAt.Time) != 1 {
			t.Fatalf("%s: due %v with outcome %q", outcome, ok, row.RestoreOutcome)
		}
	}

	// The newest backup row of the current tenure; one from before it does not count.
	exec(`UPDATE portal_machines SET tenure_started_at = now() - interval '2 days' WHERE id = $1`, machine)
	exec(`INSERT INTO portal_backups (machine_id, cluster_id, vmid, node, storage, state, created_at)
	      VALUES ($1, $2, 100, 'pve-01', 'store01', 'present', now() - interval '1 day'),
	             ($1, $2, 100, 'pve-01', 'store01', 'failed', now() - interval '3 days')`, machine, cluster)
	newest, err := q.GetNewestPortalBackupOfMachine(ctx, machine)
	if err != nil || newest.State != "present" {
		t.Errorf("newest = %+v %v, want the present one", newest, err)
	}
}
