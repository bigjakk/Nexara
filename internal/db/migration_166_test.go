package db

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	gen "github.com/bigjakk/nexara/internal/db/generated"
)

// Fixed ids, so a run that dies before its cleanup leaves rows the next deletes.
var (
	m166Cluster = uuid.MustParse("16600000-0000-4000-8000-0000000000c1")
	m166Node    = uuid.MustParse("16600000-0000-4000-8000-0000000000b1")
)

// TestMigration166_ProxmoxIdentities: a cluster and a guest stored before 000166
// read as not reported, the collector's writes land only on a change, and the down
// step drops the three columns. Not parallel: it migrates the shared schema.
func TestMigration166_ProxmoxIdentities(t *testing.T) {
	env := setupMigration(t)
	defer env.Cleanup()
	ctx, pool, m := env.Ctx, env.Pool, env.Migrate
	migrateUp(t, m)
	before, version, _ := migrationByName(t, "proxmox_identities")

	purge := func() {
		pctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = pool.Exec(pctx, `DELETE FROM clusters WHERE id = $1`, m166Cluster)
	}
	purge()
	defer purge()
	if err := m.Migrate(before); err != nil {
		t.Fatalf("migrate to %d: %v", before, err)
	}
	exec := func(what, sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}
	exec("cluster", `INSERT INTO clusters (id, name, api_url, token_id, token_secret_encrypted)
		VALUES ($1, 'cluster01', 'https://192.0.2.10:8006', 'tok', 'enc')`, m166Cluster)
	exec("node", `INSERT INTO nodes (id, cluster_id, name) VALUES ($1, $2, 'pve-01')`, m166Node, m166Cluster)
	exec("guest", `INSERT INTO vms (cluster_id, node_id, vmid, name, type, status)
		VALUES ($1, $2, 100, 'linux01', 'qemu', 'running')`, m166Cluster, m166Node)
	if err := m.Migrate(version); err != nil {
		t.Fatalf("migrate to %d: %v", version, err)
	}

	var clusterID, uid string
	var rtime int64
	if err := pool.QueryRow(ctx, `SELECT c.pve_cluster_id, v.uid, v.rtime FROM clusters c JOIN vms v ON v.cluster_id = c.id
		WHERE c.id = $1`, m166Cluster).Scan(&clusterID, &uid, &rtime); err != nil || clusterID != "" || uid != "" || rtime != 0 {
		t.Fatalf("the old rows read cluster ID %q, uid %q, rtime %d (%v), want none reported", clusterID, uid, rtime, err)
	}
	q := gen.New(pool)
	identity := gen.SetVMIdentityParams{ClusterID: m166Cluster, Vmid: 100, Uid: "abcdefghij234567klmn", Rtime: 1764200000000}
	for i, want := range []int64{1, 0} {
		if n, err := q.SetVMIdentity(ctx, identity); err != nil || n != want {
			t.Errorf("SetVMIdentity write %d changed %d rows (%v), want %d", i+1, n, err, want)
		}
	}
	updatedAt := func() time.Time {
		t.Helper()
		if err := q.SetClusterPVEClusterID(ctx, gen.SetClusterPVEClusterIDParams{ID: m166Cluster, PveClusterID: "abcdefghij234567klmn"}); err != nil {
			t.Fatalf("SetClusterPVEClusterID: %v", err)
		}
		var at time.Time
		var stored string
		if err := pool.QueryRow(ctx, `SELECT updated_at, pve_cluster_id FROM clusters WHERE id = $1`, m166Cluster).
			Scan(&at, &stored); err != nil || stored != "abcdefghij234567klmn" {
			t.Fatalf("the cluster ID reads %q (%v)", stored, err)
		}
		return at
	}
	if first, again := updatedAt(), updatedAt(); !again.Equal(first) {
		t.Errorf("recording the same cluster ID again wrote the row (updated_at %v, then %v)", first, again)
	}

	if err := m.Migrate(before); err != nil {
		t.Fatalf("down to %d: %v", before, err)
	}
	var left int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns
		WHERE (table_name = 'clusters' AND column_name = 'pve_cluster_id')
		   OR (table_name = 'vms' AND column_name IN ('uid', 'rtime'))`).Scan(&left); err != nil || left != 0 {
		t.Errorf("after the down step %d of the three columns remain (%v)", left, err)
	}
	migrateUp(t, m)
}
