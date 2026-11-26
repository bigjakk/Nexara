package db

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	gen "github.com/bigjakk/nexara/internal/db/generated"
)

// A PBS's stale rows are pruned by what its listing showed: what a listing
// showed but failed to write stays, in its own namespace only; a namespace that
// could not be listed, or every one but the root of a datastore whose
// namespaces could not be, keeps its rows for a day and no longer; the rest
// that is stale — a datastore no longer listed included — goes. Nil lists
// spare nothing.
//
// Not parallel: it shares the migrated test database with the package.
func TestDeleteStalePBSRowsKeepWhatTheListingShowed(t *testing.T) {
	env := setupMigration(t)
	defer env.Cleanup()
	migrateUp(t, env.Migrate)
	ctx, pool, q := env.Ctx, env.Pool, gen.New(env.Pool)
	server := uuid.MustParse("128b0000-0000-4000-8000-0000000000b1")
	purge := func() {
		pctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = pool.Exec(pctx, `DELETE FROM pbs_servers WHERE id = $1`, server)
	}
	purge()
	defer purge()
	// backup_time and namespace name each row: 2 was seen just now;
	// datastore02's root cannot be listed, 6 a day and more ago; datastore03 is
	// no longer listed; 5 and 9@ns01 were listed but failed to write;
	// datastore01's namespaces cannot be listed (7@ns01).
	if _, err := pool.Exec(ctx, `WITH s AS (INSERT INTO pbs_servers (id, name, api_url, token_id, token_secret_encrypted)
			VALUES ($1, 'pbs01', 'https://192.0.2.20:8007', 'tok', 'enc') RETURNING id),
		snaps AS (INSERT INTO pbs_snapshots (pbs_server_id, datastore, ns, backup_type, backup_id, backup_time, last_seen_at)
			SELECT s.id, v.store, v.ns, 'vm', '100', v.at, now() - v.age::interval
			FROM s, (VALUES ('datastore01', '', 1, '1 hour'), ('datastore01', '', 2, '0 s'), ('datastore02', '', 3, '1 hour'),
				('datastore03', '', 4, '1 hour'), ('datastore01', '', 5, '1 hour'), ('datastore02', '', 6, '30 hours'),
				('datastore01', 'ns01', 7, '1 hour'), ('datastore02', 'ns01', 8, '1 hour'), ('datastore02', 'ns01', 9, '1 hour'),
				('datastore02', 'ns02', 9, '1 hour'))
				AS v(store, ns, at, age))
		INSERT INTO pbs_sync_jobs (pbs_server_id, job_id, store, last_seen_at)
		SELECT s.id, j, 'datastore01', now() - interval '1 hour' FROM s, unnest(ARRAY['s-01', 's-02']) AS j`, server); err != nil {
		t.Fatal(err)
	}
	left := func(sql string) string {
		t.Helper()
		var got []string
		if err := pool.QueryRow(ctx, sql, server).Scan(&got); err != nil {
			t.Fatal(err)
		}
		return fmt.Sprint(got)
	}
	snapshots := `SELECT coalesce(array_agg(backup_time::text || CASE WHEN ns = '' THEN '' ELSE '@' || ns END
		ORDER BY backup_time, ns), '{}') FROM pbs_snapshots WHERE pbs_server_id = $1`
	for _, step := range []struct {
		kept, unlistable string
		namespaces       []string
		want             string
	}{
		{`[{"datastore":"datastore01","ns":"","backup_type":"vm","backup_id":"100","backup_time":5},
			{"datastore":"datastore02","ns":"ns01","backup_type":"vm","backup_id":"100","backup_time":9}]`,
			`[{"datastore":"datastore02","ns":""}]`, []string{"datastore01"}, "[2 3 5 7@ns01 9@ns01]"},
		{"", "", nil, "[2]"},
	} {
		var kept, unlistable json.RawMessage
		if step.kept != "" {
			kept, unlistable = json.RawMessage(step.kept), json.RawMessage(step.unlistable)
		}
		if err := q.DeleteStalePBSSnapshots(ctx, gen.DeleteStalePBSSnapshotsParams{
			PbsServerID: server, GraceSeconds: 600, Kept: kept, Unlistable: unlistable,
			NamespacesUnlisted: step.namespaces,
		}); err != nil {
			t.Fatal(err)
		}
		if got := left(snapshots); got != step.want {
			t.Fatalf("keeping %s, %s and %v: left %s, want %s", step.kept, step.unlistable, step.namespaces, got, step.want)
		}
	}
	if err := q.DeleteStalePBSSyncJobs(ctx, gen.DeleteStalePBSSyncJobsParams{
		PbsServerID: server, Kept: []string{"s-01"}, GraceSeconds: 600,
	}); err != nil {
		t.Fatal(err)
	}
	if got := left(`SELECT coalesce(array_agg(job_id ORDER BY job_id), '{}') FROM pbs_sync_jobs WHERE pbs_server_id = $1`); got != "[s-01]" {
		t.Fatalf("sync jobs left %s, want the one kept", got)
	}
}
