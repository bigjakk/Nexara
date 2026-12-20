package db

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"

	gen "github.com/bigjakk/nexara/internal/db/generated"
)

// pbsJobConfigServer is fixed, so a run that dies before its cleanup leaves rows the next deletes.
var pbsJobConfigServer = uuid.MustParse("16500000-0000-4000-8000-0000000000c1")

// TestPBSJobConfigChanges runs 000165's trigger and the collector's rules for
// PBS jobs: a change of any config key is recorded by its PBS name (one a column
// names, once), and a config filled for the first time records nothing. A
// write of Nexara's explains its own job's change of its own direction, and
// only the fields it lists, so an edit made on the PBS meanwhile still shows.
//
// Not parallel: it shares the migrated test database with the package.
func TestPBSJobConfigChanges(t *testing.T) {
	env := setupMigration(t)
	defer env.Cleanup()
	migrateUp(t, env.Migrate)
	ctx, pool, q := env.Ctx, env.Pool, gen.New(env.Pool)
	server := pbsJobConfigServer
	purge := func() {
		pctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = pool.Exec(pctx, `DELETE FROM audit_log WHERE resource_type = 'pbs_server' AND resource_id = $1`, server.String())
		_, _ = pool.Exec(pctx, `DELETE FROM pbs_servers WHERE id = $1`, server)
		_, _ = pool.Exec(pctx, `DELETE FROM cluster_object_changes WHERE cluster_id IS NULL AND resource_id = $1`, server.String())
	}
	purge()
	defer purge()
	exec := func(what, sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}
	exec("server", `INSERT INTO pbs_servers (id, name, api_url, token_id, token_secret_encrypted)
		VALUES ($1, 'pbs01', 'https://192.0.2.20:8007', 'tok', 'enc')`, server)
	jobs := func(schedule, syncConfig, verifyConfig string) {
		t.Helper()
		raw := func(s string) []byte {
			if s == "" {
				return nil
			}
			return []byte(s)
		}
		if _, err := q.UpsertPBSSyncJob(ctx, gen.UpsertPBSSyncJobParams{PbsServerID: server, JobID: "s-01",
			Store: "datastore01", Remote: "remote01", RemoteStore: "datastore02", Schedule: schedule,
			Config: raw(syncConfig)}); err != nil {
			t.Fatalf("sync job: %v", err)
		}
		if _, err := q.UpsertPBSVerifyJob(ctx, gen.UpsertPBSVerifyJobParams{PbsServerID: server, JobID: "s-01",
			Store: "datastore01", Config: raw(verifyConfig)}); err != nil {
			t.Fatalf("verify job: %v", err)
		}
	}
	type change struct {
		Type, Fields string
	}
	changes := func() []change {
		t.Helper()
		rows, err := pool.Query(ctx, `SELECT detail->>'job_type', fields FROM cluster_object_changes
			WHERE cluster_id IS NULL AND resource_id = $1 ORDER BY detail->>'job_type'`, server.String())
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []change
		for rows.Next() {
			var c change
			var fields []string
			if err := rows.Scan(&c.Type, &fields); err != nil {
				t.Fatal(err)
			}
			c.Fields = fmt.Sprint(fields)
			out = append(out, c)
		}
		return out
	}

	jobs("hourly", "", "")
	for _, jobType := range []string{"sync", "verify"} {
		if err := q.MarkPBSJobBaseline(ctx, gen.MarkPBSJobBaselineParams{PbsServerID: server, JobType: jobType}); err != nil {
			t.Fatal(err)
		}
	}
	jobs("hourly", `{"id":"s-01","remove-vanished":false,"schedule":"hourly","store":"datastore01"}`,
		`{"id":"s-01","store":"datastore01"}`)
	if got := changes(); len(got) != 0 {
		t.Fatalf("filling the configs recorded %+v", got)
	}
	jobs("daily", `{"id":"s-01","remove-vanished":true,"schedule":"daily","store":"datastore01"}`,
		`{"id":"s-01","ns":"ns01","store":"datastore01"}`)
	if got := fmt.Sprint(changes()); got != "[{sync [schedule remove-vanished]} {verify [ns]}]" {
		t.Fatalf("recorded %s, want the sync job's schedule and remove-vanished, the verify job's ns", got)
	}

	// Each change below is left unexplained by one comparison alone, on a row
	// otherwise its explanation: the verify job s-01 by the job type, s-02 by
	// the job id, s-04 by the action (a run), s-05 by the fields its row
	// lists, s-08 by its row's fields_unverified, s-07 by the direction. s-01,
	// s-06 and s-09 (a removal) are the writes' own.
	for _, c := range []struct {
		job, change string
		fields      []string
	}{{"s-02", "changed", []string{"comment"}}, {"s-04", "changed", []string{"owner"}},
		{"s-05", "changed", []string{"comment", "owner"}}, {"s-06", "added", []string{}}, {"s-07", "added", []string{}},
		{"s-08", "changed", []string{"comment"}}, {"s-09", "removed", []string{}}} {
		exec("change", `INSERT INTO cluster_object_changes (resource_type, resource_id, change, fields, detail,
				observed_by, last_seen_at)
			VALUES ('pbs_server', $1, $2, $3, jsonb_build_object('job', $4::text, 'job_type', 'sync',
				'datastore', 'datastore01'), 'trigger', now())`, server.String(), c.change, c.fields, c.job)
	}
	exec("settle", `UPDATE cluster_object_changes SET observed_at = now() - interval '1 hour',
		last_seen_at = now() - interval '70 minutes' WHERE cluster_id IS NULL AND resource_id = $1`, server.String())
	row := func(action, details string, minutesAgo int) string {
		t.Helper()
		var id uuid.UUID
		if err := pool.QueryRow(ctx, `INSERT INTO audit_log (user_id, resource_type, resource_id, action, details, created_at)
			VALUES ($1, 'pbs_server', $2, $3, $4::jsonb, now() - make_interval(mins => $5::int)) RETURNING id`,
			systemUserID, server.String(), action, details, minutesAgo).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id.String()
	}
	edit := row("sync_job_updated", `{"job_id":"s-01","job_type":"sync","fields":["schedule","remove-vanished"]}`, 66)
	row("sync_job_updated", `{"job_id":"s-01","job_type":"sync","fields":["ns"]}`, 65)
	row("sync_job_updated", `{"job_id":"s-03","job_type":"sync","fields":["comment"]}`, 65)
	row("sync_job_triggered", `{"job_id":"s-04","job_type":"sync","fields":["owner"]}`, 65)
	row("sync_job_updated", `{"job_id":"s-05","job_type":"sync","fields":["comment"]}`, 65)
	created := row("sync_job_created", `{"job_id":"s-06","job_type":"sync"}`, 65)
	row("sync_job_updated", `{"job_id":"s-07","job_type":"sync"}`, 65)
	row("sync_job_updated", `{"job_id":"s-08","job_type":"sync","fields":["comment"],"fields_unverified":true}`, 65)
	deleted := row("sync_job_deleted", `{"job_id":"s-09","job_type":"sync"}`, 65)
	rules, err := os.ReadFile("../collector/testdata/observed_global_rules.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := q.ClassifyGlobalObjectChanges(ctx, gen.ClassifyGlobalObjectChangesParams{
		Rules: rules, LookbackSeconds: 3600, SettledBefore: time.Now().Add(-5 * time.Minute), MaxRows: 1000,
	}); err != nil {
		t.Fatalf("classify: %v", err)
	}
	rows, err := pool.Query(ctx, `SELECT detail->>'job_type' || '/' || (detail->>'job') || '/' || change,
			COALESCE(explained::text, 'undecided'), COALESCE(explained_by::text, ''), explained_unnamed IS NULL
		FROM cluster_object_changes WHERE cluster_id IS NULL AND resource_id = $1`, server.String())
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := map[string]string{}
	for rows.Next() {
		var key, explained, by string
		var named bool
		if err := rows.Scan(&key, &explained, &by, &named); err != nil {
			t.Fatal(err)
		}
		got[key] = fmt.Sprintf("%s %s %v", explained, by, named)
	}
	want := map[string]string{
		"sync/s-01/changed": "true " + edit + " true", "verify/s-01/changed": "false  true",
		"sync/s-02/changed": "false  true", "sync/s-04/changed": "false  true", "sync/s-05/changed": "false  true",
		"sync/s-06/added": "true " + created + " true", "sync/s-07/added": "false  true",
		"sync/s-08/changed": "false  true", "sync/s-09/removed": "true " + deleted + " true",
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("verdicts (explained, by, every field named):\n got %v\nwant %v", got, want)
	}
}
