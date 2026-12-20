package db

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	gen "github.com/bigjakk/nexara/internal/db/generated"
)

// TestListPVEStoragesOfPBSServer protects what the PBS power confirm names: each storage the archive
// pass tied to the server, once (not once per node), and never another server's or an untied listing.
// Not parallel: it seeds the shared database. Skipped unless NEXARA_TEST_DB_URL names a throwaway one.
func TestListPVEStoragesOfPBSServer(t *testing.T) {
	env := setupMigration(t)
	defer env.Cleanup()
	ctx, pool := env.Ctx, env.Pool
	migrateUp(t, env.Migrate)

	clusterA, clusterB := uuid.MustParse("13850000-0000-4000-8000-00000000000a"), uuid.MustParse("13850000-0000-4000-8000-00000000000b")
	server, other := uuid.MustParse("13850000-0000-4000-8000-0000000000f1"), uuid.MustParse("13850000-0000-4000-8000-0000000000f2")
	purge := func() {
		pctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = pool.Exec(pctx, `DELETE FROM clusters WHERE id = ANY($1)`, []uuid.UUID{clusterA, clusterB})
		_, _ = pool.Exec(pctx, `DELETE FROM pbs_servers WHERE id = ANY($1)`, []uuid.UUID{server, other})
	}
	purge()
	defer purge()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	for id, name := range map[uuid.UUID]string{clusterA: "cluster01", clusterB: "cluster02"} {
		exec(`INSERT INTO clusters (id, name, api_url, token_id, token_secret_encrypted) VALUES ($1, $2, 'https://cluster.invalid:8006', 'test@pam!t', 'x')`, id, name)
	}
	for _, id := range []uuid.UUID{server, other} {
		exec(`INSERT INTO pbs_servers (id, name, api_url, token_id, token_secret_encrypted) VALUES ($1, $2, 'https://pbs.invalid:8007', 'test@pbs!t', 'x')`, id, "pbs-"+id.String())
	}
	listing := func(cluster uuid.UUID, storage, node, state string, tied *uuid.UUID) {
		exec(`INSERT INTO pve_backup_listings (cluster_id, storage, node, storage_type, datastore, state, pbs_server_id) VALUES ($1, $2, $3, 'pbs', 'datastore01', $4, $5)`,
			cluster, storage, node, state, tied)
	}
	listing(clusterB, "store02", "", "registered_pbs", &server)
	listing(clusterA, "store01", "pve-01", "registered_pbs", &server)
	listing(clusterA, "store01", "pve-02", "registered_pbs", &server) // the same storage on another node
	listing(clusterA, "store03", "", "registered_pbs", &other)
	listing(clusterA, "store04", "", "listed", nil)

	rows, err := gen.New(pool).ListPVEStoragesOfPBSServer(ctx, server)
	if err != nil {
		t.Fatal(err)
	}
	want := []gen.ListPVEStoragesOfPBSServerRow{{ClusterID: clusterA, ClusterName: "cluster01", Storage: "store01"}, {ClusterID: clusterB, ClusterName: "cluster02", Storage: "store02"}}
	if len(rows) != len(want) || rows[0] != want[0] || rows[1] != want[1] {
		t.Errorf("rows = %+v, want %+v", rows, want)
	}
}
