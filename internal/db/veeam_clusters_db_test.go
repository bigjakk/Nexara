package db

import (
	"context"
	"errors"
	"maps"
	"testing"
	"time"

	"github.com/golang-migrate/migrate/v4"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	gen "github.com/bigjakk/nexara/internal/db/generated"
)

// Fixed ids so a run that aborts before its purge leaves rows the next run's
// up-front purge can find.
var (
	vkClusterA = uuid.MustParse("9d000000-0000-4000-8000-000000000001")
	vkClusterB = uuid.MustParse("9d000000-0000-4000-8000-000000000002")
	vkServer   = uuid.MustParse("9d000000-0000-4000-8000-000000000003")
	vkPlatform = uuid.MustParse("9d000000-0000-4000-8000-000000000004")
	vkVeeamA   = uuid.MustParse("9d000000-0000-4000-8000-000000000005")
	vkVeeamB   = uuid.MustParse("9d000000-0000-4000-8000-000000000006")
)

// purgeVeeamClusterFixture drops everything the two tests below seed; the
// Veeam server's rows and the clusters' rows cascade.
func purgeVeeamClusterFixture(env *migrationTestEnv) func() {
	return func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = env.Pool.Exec(ctx, `DELETE FROM veeam_servers WHERE id = $1`, vkServer)
		_, _ = env.Pool.Exec(ctx, `DELETE FROM clusters WHERE id = ANY($1)`, []uuid.UUID{vkClusterA, vkClusterB})
	}
}

func seedVeeamClusterBase(t *testing.T, env *migrationTestEnv) {
	t.Helper()
	for _, stmt := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO clusters (id, name, api_url, token_id, token_secret_encrypted, corosync_name)
		  VALUES ($1, 'veeam-clusters-a', 'https://a.invalid:8006', 't@pam!t', 'x', 'cluster01'),
		         ($2, 'veeam-clusters-b', 'https://b.invalid:8006', 't@pam!t', 'x', 'cluster02')`,
			[]any{vkClusterA, vkClusterB}},
		{`INSERT INTO nodes (cluster_id, name, address) VALUES ($1, 'pve-01', '192.0.2.10'), ($2, 'pve-02', '192.0.2.11')`,
			[]any{vkClusterA, vkClusterB}},
		{`INSERT INTO veeam_servers (id, name, base_url, username, password_encrypted)
		  VALUES ($1, 'veeam-clusters-vbr', 'https://vbr.invalid:9419', 'u', 'x')`, []any{vkServer}},
	} {
		if _, err := env.Pool.Exec(env.Ctx, stmt.sql, stmt.args...); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
}

// Migration 000168 carries every existing attribution over unchanged: the old
// platform's mapping becomes a placeholder row, and the objects, workers and
// jobs it attributed point at it. Its down step takes the placeholders away
// again. Skipped without NEXARA_TEST_DB_URL.
func TestMigration168_PlaceholdersCarryTheOldMapping(t *testing.T) {
	env := setupMigration(t)
	defer env.Cleanup()
	purge := purgeVeeamClusterFixture(env)
	purge()
	defer purge()
	ctx, pool, m := env.Ctx, env.Pool, env.Migrate

	migrateUp(t, m)
	if err := m.Migrate(167); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		t.Fatalf("migrate to 167: %v", err)
	}
	defer migrateUp(t, m)
	seedVeeamClusterBase(t, env)
	object, job := uuid.New(), uuid.New()
	for _, stmt := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO veeam_platforms (veeam_server_id, platform_id, display_name, cluster_id) VALUES ($1, $2, 'cluster01', $3)`,
			[]any{vkServer, vkPlatform, vkClusterA}},
		{`INSERT INTO veeam_backup_objects (id, veeam_server_id, veeam_object_id, platform_id, name) VALUES ($1, $2, $3, $4, 'linux01')`,
			[]any{object, vkServer, uuid.New(), vkPlatform}},
		{`INSERT INTO veeam_jobs (veeam_server_id, veeam_id, name, platform_id) VALUES ($1, $2, 'Daily-Backup', $3)`,
			[]any{vkServer, job, vkPlatform}},
		{`INSERT INTO veeam_infrastructure (veeam_server_id, veeam_ref, role, name) VALUES ($1, $2, 'worker', 'vbr01-worker01')`,
			[]any{vkServer, uuid.New()}},
	} {
		if _, err := pool.Exec(ctx, stmt.sql, stmt.args...); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}

	if err := m.Migrate(168); err != nil {
		t.Fatalf("migrate to 168: %v", err)
	}
	var holder uuid.UUID
	var mapped pgtype.UUID
	if err := pool.QueryRow(ctx,
		`SELECT id, cluster_id FROM veeam_clusters WHERE veeam_server_id = $1 AND is_placeholder AND veeam_ref = $2`,
		vkServer, "platform:"+vkPlatform.String()).Scan(&holder, &mapped); err != nil {
		t.Fatalf("read placeholder: %v", err)
	}
	if !mapped.Valid || uuid.UUID(mapped.Bytes) != vkClusterA {
		t.Errorf("placeholder cluster_id = %v, want the old platform's %v", mapped, vkClusterA)
	}
	var pointing int
	if err := pool.QueryRow(ctx,
		`SELECT (SELECT count(*) FROM veeam_backup_objects WHERE id = $1 AND veeam_cluster_ref = $3)
		      + (SELECT count(*) FROM veeam_job_clusters WHERE job_veeam_id = $2 AND veeam_cluster_ref = $3)
		      + (SELECT count(*) FROM veeam_infrastructure WHERE veeam_server_id = $4 AND veeam_cluster_ref = $3)`,
		object, job, holder, vkServer).Scan(&pointing); err != nil {
		t.Fatalf("read references: %v", err)
	}
	if pointing != 3 {
		t.Errorf("%d of the object, the job and the worker point at the placeholder, want all 3", pointing)
	}

	if err := m.Migrate(167); err != nil {
		t.Fatalf("migrate back to 167: %v", err)
	}
	var left int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM veeam_clusters WHERE veeam_server_id = $1`, vkServer).Scan(&left); err != nil {
		t.Fatalf("count after down: %v", err)
	}
	if left != 0 {
		t.Errorf("%d Veeam clusters left after 168's down step, want 0", left)
	}
}

// The queries that attribute a job and its runs, on one Veeam server
// protecting two clusters. Skipped without NEXARA_TEST_DB_URL.
func TestVeeamClusterAttributionQueries(t *testing.T) {
	env := setupMigration(t)
	defer env.Cleanup()
	purge := purgeVeeamClusterFixture(env)
	purge()
	defer purge()
	ctx, pool := env.Ctx, env.Pool
	migrateUp(t, env.Migrate)
	seedVeeamClusterBase(t, env)
	q := gen.New(pool)

	// Identity: the corosync name, and every node Veeam lists by address or by
	// an FQDN whose first label is the node's name.
	// by_address is what confirms a name match on its own.
	for _, tc := range []struct {
		name  string
		nodes []string
		want  []gen.IdentifyVeeamClusterRow
	}{
		{"cluster01", []string{"pve-01.example.com"}, []gen.IdentifyVeeamClusterRow{{ID: vkClusterA}}},
		{"CLUSTER02", []string{"192.0.2.11"}, []gen.IdentifyVeeamClusterRow{{ID: vkClusterB, ByAddress: true}}},
		{"cluster01", []string{"pve-01.example.com", "pve-09.example.com"}, nil},
		{"cluster01", nil, nil},
	} {
		got, err := q.IdentifyVeeamCluster(ctx, gen.IdentifyVeeamClusterParams{Name: tc.name, NodeNames: tc.nodes})
		if err != nil {
			t.Fatalf("IdentifyVeeamCluster: %v", err)
		}
		if len(got) != len(tc.want) || (len(got) == 1 && got[0] != tc.want[0]) {
			t.Errorf("IdentifyVeeamCluster(%s, %v) = %+v, want %+v", tc.name, tc.nodes, got, tc.want)
		}
	}

	objA, objB, objOrphan, objHeld := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	backupA, backupB, backupHeld := uuid.New(), uuid.New(), uuid.New()
	jobA, jobB, jobNames, jobAmbiguous, jobQuiet, jobHeld := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	holder, jobGone, runGone := uuid.New(), uuid.New(), uuid.New()
	for _, stmt := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO veeam_clusters (id, veeam_server_id, veeam_ref, name, cluster_id)
		  VALUES ($1, $3, 'ref-a', 'cluster01', $4), ($2, $3, 'ref-b', 'cluster02', $5)`,
			[]any{vkVeeamA, vkVeeamB, vkServer, vkClusterA, vkClusterB}},
		// An earlier mapping, holding a backup no evidence placed.
		{`INSERT INTO veeam_clusters (id, veeam_server_id, veeam_ref, is_placeholder, cluster_id)
		  VALUES ($1, $2, 'platform:held', true, $3)`, []any{holder, vkServer, vkClusterA}},
		{`INSERT INTO veeam_backup_objects (id, veeam_server_id, veeam_object_id, name, veeam_cluster_ref)
		  VALUES ($1, $2, $3, 'gone-long-ago', $4)`, []any{objHeld, vkServer, uuid.New(), holder}},
		{`INSERT INTO veeam_inventory_vms (veeam_cluster_ref, vmid, name, smbios_uuid)
		  VALUES ($1, 101, 'linux01', '3c9e1a7b-5d2f-4e8a-9b6c-0d4f2a8e6c1b'), ($2, 100, 'linux02', 'aa'),
		         ($1, 102, 'dc01', 'bb'), ($2, 102, 'dc01', 'cc')`, []any{vkVeeamA, vkVeeamB}},
		{`INSERT INTO veeam_backup_objects (id, veeam_server_id, veeam_object_id, smbios_uuid, name, veeam_cluster_ref)
		  VALUES ($1, $4, $5, '', 'linux01', $6), ($2, $4, $7, '', 'linux02', $8),
		         ($3, $4, $9, '3C9E1A7B-5D2F-4E8A-9B6C-0D4F2A8E6C1B', 'linux01-old', $6)`,
			[]any{objA, objB, objOrphan, vkServer, uuid.New(), vkVeeamA, uuid.New(), vkVeeamB, uuid.New()}},
		{`INSERT INTO veeam_backups (veeam_server_id, veeam_id, name, job_veeam_id)
		  VALUES ($1, $2, 'b-a', $3), ($1, $4, 'b-b', $5), ($1, $6, 'b-held', $7)`,
			[]any{vkServer, backupA, jobA, backupB, jobB, backupHeld, jobHeld}},
		// job-b's backup holds cluster02's guest and the placeholder's; job-held
		// only the placeholder's.
		{`INSERT INTO veeam_restore_points (veeam_server_id, backup_object_id, veeam_id, creation_time, backup_id)
		  VALUES ($1, $2, $3, now(), $4), ($1, $5, $6, now(), $7), ($1, $8, $9, now(), $7), ($1, $8, $10, now(), $11)`,
			[]any{vkServer, objA, uuid.New(), backupA, objB, uuid.New(), backupB, objHeld, uuid.New(), uuid.New(), backupHeld}},
		{`INSERT INTO veeam_jobs (veeam_server_id, veeam_id, name, last_run_guests)
		  VALUES ($1, $2, 'job-a', NULL), ($1, $3, 'job-b', NULL), ($1, $4, 'job-names', '{linux02}'),
		         ($1, $5, 'job-ambiguous', '{linux01,dc01}'), ($1, $6, 'job-quiet', NULL), ($1, $7, 'job-held', NULL)`,
			[]any{vkServer, jobA, jobB, jobNames, jobAmbiguous, jobQuiet, jobHeld}},
		// A job whose derivation comes back empty keeps what it had.
		{`INSERT INTO veeam_job_clusters (veeam_server_id, job_veeam_id, veeam_cluster_ref) VALUES ($1, $2, $3)`,
			[]any{vkServer, jobQuiet, vkVeeamB}},
		{`INSERT INTO veeam_sessions (veeam_server_id, veeam_id, job_veeam_id, name, state, result, creation_time)
		  VALUES ($1, $2, $3, 'job-a', 'Stopped', 'Failed', now()), ($1, $4, $5, 'job-b', 'Stopped', 'Failed', now())`,
			[]any{vkServer, uuid.New(), jobA, uuid.New(), jobB}},
		// A run of a job Veeam no longer has: its clusters stay, its flag does not.
		{`INSERT INTO veeam_job_clusters (veeam_server_id, job_veeam_id, veeam_cluster_ref) VALUES ($1, $2, $3)`,
			[]any{vkServer, jobGone, vkVeeamA}},
		{`INSERT INTO veeam_sessions (veeam_server_id, veeam_id, job_veeam_id, name, state, result, creation_time)
		  VALUES ($1, $2, $3, 'job-gone', 'Stopped', 'Success', now()), ($1, $4, $5, 'job-ambiguous', 'Stopped', 'Failed', now())`,
			[]any{vkServer, runGone, jobGone, uuid.New(), jobAmbiguous}},
	} {
		if _, err := pool.Exec(ctx, stmt.sql, stmt.args...); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}

	if err := q.DeriveVeeamJobClusters(ctx, gen.DeriveVeeamJobClustersParams{VeeamServerID: vkServer}); err != nil {
		t.Fatalf("DeriveVeeamJobClusters: %v", err)
	}
	refsOf := func(job uuid.UUID) []uuid.UUID {
		t.Helper()
		refs, err := q.ListVeeamJobClusterRefs(ctx, gen.ListVeeamJobClusterRefsParams{VeeamServerID: vkServer, JobVeeamID: job})
		if err != nil {
			t.Fatalf("ListVeeamJobClusterRefs: %v", err)
		}
		return refs
	}
	for _, tc := range []struct {
		name string
		job  uuid.UUID
		want []uuid.UUID
	}{
		{"by its restore points", jobA, []uuid.UUID{vkVeeamA}},
		// The placeholder's backup in it does not hand it to cluster01.
		{"by its restore points, the placeholder left out", jobB, []uuid.UUID{vkVeeamB}},
		{"a placeholder is all it has", jobHeld, []uuid.UUID{holder}},
		{"by its last run's guest names", jobNames, []uuid.UUID{vkVeeamB}},
		{"a placed name, beside an ambiguous one", jobAmbiguous, []uuid.UUID{vkVeeamA}},
		{"nothing derived keeps what it had", jobQuiet, []uuid.UUID{vkVeeamB}},
	} {
		if got := refsOf(tc.job); len(got) != len(tc.want) || got[0] != tc.want[0] {
			t.Errorf("%s: job clusters = %v, want %v", tc.name, got, tc.want)
		}
	}
	var unresolved bool
	if err := pool.QueryRow(ctx, `SELECT clusters_unresolved FROM veeam_jobs WHERE veeam_id = $1`, jobAmbiguous).Scan(&unresolved); err != nil {
		t.Fatalf("read flag: %v", err)
	}
	if !unresolved {
		t.Error("a job whose last run named a guest two clusters hold is not marked unresolved")
	}
	// One root: every job can only have run against it.
	if err := q.DeriveVeeamJobClusters(ctx, gen.DeriveVeeamJobClustersParams{
		VeeamServerID: vkServer, SingleRoot: pgtype.UUID{Bytes: vkVeeamA, Valid: true},
	}); err != nil {
		t.Fatalf("DeriveVeeamJobClusters single root: %v", err)
	}
	if got := refsOf(jobB); len(got) != 1 || got[0] != vkVeeamA {
		t.Errorf("one-root server: job-b clusters = %v, want only the root", got)
	}
	if err := q.DeriveVeeamJobClusters(ctx, gen.DeriveVeeamJobClustersParams{VeeamServerID: vkServer}); err != nil {
		t.Fatalf("DeriveVeeamJobClusters again: %v", err)
	}

	// Runs follow their job: nil lifts the filter, a non-nil empty slice
	// matches nothing. cluster01's are job-a's, job-gone's and job-ambiguous's.
	for _, tc := range []struct {
		name string
		refs []uuid.UUID
		want int
	}{
		{"unrestricted", nil, 4}, {"cluster01 only", []uuid.UUID{vkVeeamA}, 3}, {"nothing visible", []uuid.UUID{}, 0},
	} {
		rows, err := q.ListVeeamSessionsByServer(ctx, gen.ListVeeamSessionsByServerParams{
			VeeamServerID: vkServer, VeeamClusterRefs: tc.refs, RowLimit: 50,
		})
		if err != nil {
			t.Fatalf("ListVeeamSessionsByServer: %v", err)
		}
		if len(rows) != tc.want {
			t.Errorf("%s: %d runs, want %d", tc.name, len(rows), tc.want)
		}
	}

	runs, err := q.ListVeeamSessionsByServer(ctx, gen.ListVeeamSessionsByServerParams{VeeamServerID: vkServer, RowLimit: 50})
	if err != nil {
		t.Fatalf("ListVeeamSessionsByServer: %v", err)
	}
	for _, r := range runs {
		if r.VeeamID == runGone && !r.JobClustersUnresolved {
			t.Error("a run of a job Veeam no longer has reads as resolved; its message would reach partial viewers")
		}
	}

	stats, err := q.GetClusterVeeamJobFailureStats(ctx, vkClusterA)
	if err != nil {
		t.Fatalf("GetClusterVeeamJobFailureStats: %v", err)
	}
	if stats.FailedCount != 2 || stats.FailedNames != "job-a, job-ambiguous" {
		t.Errorf("cluster01's failed jobs = %d %q, want job-a and job-ambiguous", stats.FailedCount, stats.FailedNames)
	}

	// The report leaves out the message of a run whose job may reach another
	// cluster: one with an unplaced guest, or one Veeam no longer has.
	window, err := q.ListVeeamSessionsForClusterInWindow(ctx, gen.ListVeeamSessionsForClusterInWindowParams{
		ClusterID: vkClusterA, Since: time.Now().Add(-time.Hour), Until: time.Now().Add(time.Hour), RowLimit: 50,
	})
	if err != nil {
		t.Fatalf("ListVeeamSessionsForClusterInWindow: %v", err)
	}
	reports := map[string]bool{}
	for _, r := range window {
		reports[r.Name] = r.ReachesOtherClusters
	}
	// job-b's run is cluster02's alone and must not be in cluster01's report.
	if want := map[string]bool{"job-a": false, "job-gone": true, "job-ambiguous": true}; !maps.Equal(reports, want) {
		t.Errorf("cluster01's report runs (name: reaches other clusters) = %v, want %v", reports, want)
	}

	// Run guests are placed across the whole server: dc01 is in both
	// inventories, so it is placed nowhere (left out, which the handler reads
	// as unplaced), even for a run of cluster01's job.
	guests, err := q.ResolveVeeamTaskGuests(ctx, vkServer)
	if err != nil {
		t.Fatalf("ResolveVeeamTaskGuests: %v", err)
	}
	var sawLinux02 bool
	for _, g := range guests {
		switch g.GuestName {
		case "dc01":
			if g.VeeamClusterRef.Valid {
				t.Errorf("dc01, which both clusters hold, was placed on %v", g.VeeamClusterRef)
			}
		case "linux02":
			sawLinux02 = true
			if !g.VeeamClusterRef.Valid || uuid.UUID(g.VeeamClusterRef.Bytes) != vkVeeamB {
				t.Errorf("linux02 placed on %v, want cluster02's row", g.VeeamClusterRef)
			}
		}
	}
	if !sawLinux02 {
		t.Errorf("run guests = %+v, want linux02 among them", guests)
	}

	// A backup whose smbios uuid cluster01's inventory still lists is a live
	// guest Nexara has not scanned, not an orphan.
	orphans, err := q.ListVeeamOrphanedObjects(ctx, vkServer)
	if err != nil {
		t.Fatalf("ListVeeamOrphanedObjects: %v", err)
	}
	for _, o := range orphans {
		if o.ID == objOrphan {
			t.Errorf("%s is listed as an orphan while its cluster's inventory holds its uuid", o.Name)
		}
	}

	// A real row the listing no longer names loses its stored guests once the
	// grace has passed since it was last listed (cluster02 was, just now); a
	// listed one keeps them.
	for _, step := range []struct {
		grace        int32
		wantA, wantB int
	}{{3600, 2, 2}, {0, 2, 0}} {
		if _, err := q.DeleteVeeamInventoryOfUnlistedClusters(ctx, gen.DeleteVeeamInventoryOfUnlistedClustersParams{
			VeeamServerID: vkServer, Listed: []uuid.UUID{vkVeeamA}, GraceSeconds: step.grace,
		}); err != nil {
			t.Fatalf("DeleteVeeamInventoryOfUnlistedClusters: %v", err)
		}
		var keptA, keptB int
		if err := pool.QueryRow(ctx,
			`SELECT count(*) FILTER (WHERE veeam_cluster_ref = $1), count(*) FILTER (WHERE veeam_cluster_ref = $2) FROM veeam_inventory_vms`,
			vkVeeamA, vkVeeamB).Scan(&keptA, &keptB); err != nil {
			t.Fatalf("count inventories: %v", err)
		}
		if keptA != step.wantA || keptB != step.wantB {
			t.Errorf("after a sweep with %ds grace cluster01 holds %d guests and cluster02 %d, want %d and %d",
				step.grace, keptA, keptB, step.wantA, step.wantB)
		}
	}

	// "Not managed here" is a way of being unmapped: any later write clears it,
	// and it never lands beside a cluster or on an earlier mapping.
	for _, tc := range []struct {
		name    string
		row     uuid.UUID
		cluster pgtype.UUID
		mark    bool
		want    bool
	}{
		{"marked", vkVeeamB, pgtype.UUID{}, true, true},
		{"Not mapped clears it", vkVeeamB, pgtype.UUID{}, false, false},
		{"never beside a cluster", vkVeeamB, pgtype.UUID{Bytes: vkClusterB, Valid: true}, true, false},
		{"never on an earlier mapping", holder, pgtype.UUID{}, true, false},
	} {
		got, err := q.SetVeeamClusterCluster(ctx, gen.SetVeeamClusterClusterParams{
			VeeamServerID: vkServer, ID: tc.row, ClusterID: tc.cluster, NotManaged: tc.mark,
		})
		if err != nil {
			t.Fatalf("%s: SetVeeamClusterCluster: %v", tc.name, err)
		}
		if got.NotManaged != tc.want {
			t.Errorf("%s: not_managed = %v, want %v", tc.name, got.NotManaged, tc.want)
		}
	}
}
