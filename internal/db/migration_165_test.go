package db

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	gen "github.com/bigjakk/nexara/internal/db/generated"
)

// m165Server is fixed, so a run that dies before its cleanup leaves rows the next deletes.
var m165Server = uuid.MustParse("16500000-0000-4000-8000-0000000000b1")

// TestMigration165_PBSNamespaces: a snapshot stored before 000165 reads as the root
// namespace's, after it one snapshot key is stored once per namespace, and the down
// step keeps the root's under the old key. Not parallel: it migrates the shared schema.
func TestMigration165_PBSNamespaces(t *testing.T) {
	env := setupMigration(t)
	defer env.Cleanup()
	ctx, pool, m := env.Ctx, env.Pool, env.Migrate
	migrateUp(t, m)
	before, version, _ := migrationByName(t, "pbs_namespaces")

	purge := func() {
		pctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = pool.Exec(pctx, `DELETE FROM pbs_servers WHERE id = $1`, m165Server)
	}
	purge()
	defer purge()
	exec := func(what, sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}
	count := func() int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM pbs_snapshots WHERE pbs_server_id = $1`, m165Server).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if err := m.Migrate(before); err != nil {
		t.Fatalf("migrate to %d: %v", before, err)
	}
	exec("server", `INSERT INTO pbs_servers (id, name, api_url, token_id, token_secret_encrypted)
		VALUES ($1, 'pbs01', 'https://192.0.2.20:8007', 'tok', 'enc')`, m165Server)
	exec("old snapshot", `INSERT INTO pbs_snapshots (pbs_server_id, datastore, backup_type, backup_id, backup_time)
		VALUES ($1, 'datastore01', 'vm', '100', 1)`, m165Server)
	if err := m.Migrate(version); err != nil {
		t.Fatalf("migrate to %d: %v", version, err)
	}

	var ns, verifyState, cryptMode string
	if err := pool.QueryRow(ctx, `SELECT ns, verify_state, crypt_mode FROM pbs_snapshots WHERE pbs_server_id = $1`,
		m165Server).Scan(&ns, &verifyState, &cryptMode); err != nil || ns != "" || verifyState != "" || cryptMode != "" {
		t.Fatalf("the old snapshot reads ns %q, verify_state %q, crypt_mode %q (%v), want the root's, unset", ns, verifyState, cryptMode, err)
	}
	q := gen.New(pool)
	for _, space := range []string{"", "ns01", "ns01"} {
		if _, err := q.UpsertPBSSnapshot(ctx, gen.UpsertPBSSnapshotParams{PbsServerID: m165Server, Datastore: "datastore01",
			Ns: space, BackupType: "vm", BackupID: "100", BackupTime: 1}); err != nil {
			t.Fatalf("upsert in %q: %v", space, err)
		}
	}
	if got := count(); got != 2 {
		t.Fatalf("one snapshot key in the root and ns01 is %d rows, want 2", got)
	}

	if err := m.Migrate(before); err != nil {
		t.Fatalf("down to %d: %v", before, err)
	}
	if got := count(); got != 1 {
		t.Errorf("after the down step %d snapshot rows remain, want the root's", got)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO pbs_snapshots (pbs_server_id, datastore, backup_type, backup_id, backup_time)
		VALUES ($1, 'datastore01', 'vm', '100', 1)`, m165Server); err == nil {
		t.Error("after the down step the old unique key does not hold")
	}
	migrateUp(t, m)
}
