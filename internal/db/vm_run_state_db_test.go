package db

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	gen "github.com/bigjakk/nexara/internal/db/generated"
)

var (
	runStateClusterID = uuid.MustParse("b5000000-0000-4000-8000-00000000000c")
	runStateNodeID    = uuid.MustParse("b5000000-0000-4000-8000-0000000000b1")
	runStateNode2ID   = uuid.MustParse("b5000000-0000-4000-8000-0000000000b2")
)

// seedRunStateCluster gives the vms tests a cluster with nodes pve-01 and
// pve-02; the returned purge deletes it, and with it its rows.
func seedRunStateCluster(t *testing.T, env *migrationTestEnv) (purge func()) {
	t.Helper()
	purge = func() {
		pctx, pcancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer pcancel()
		_, _ = env.Pool.Exec(pctx, `DELETE FROM clusters WHERE id = $1`, runStateClusterID)
	}
	purge()
	if _, err := env.Pool.Exec(env.Ctx, `INSERT INTO clusters (id, name, api_url, token_id, token_secret_encrypted)
	        VALUES ($1, 'cluster01', 'https://invalid.local', 'tok', 'enc')`, runStateClusterID); err != nil {
		t.Fatalf("seed cluster: %v", err)
	}
	if _, err := env.Pool.Exec(env.Ctx, `INSERT INTO nodes (id, cluster_id, name) VALUES ($1, $3, 'pve-01'), ($2, $3, 'pve-02')`,
		runStateNodeID, runStateNode2ID, runStateClusterID); err != nil {
		t.Fatalf("seed nodes: %v", err)
	}
	return purge
}

// The health panel's I/O-error read once keyed on lock_state = 'io-error', a
// lock Proxmox never sets, so it listed nothing; it reads QEMU's run state
// now. A finished power task (UpdateVMStatus) leaves no halted state behind.
// Skipped unless NEXARA_TEST_DB_URL names a throwaway database.
func TestVMRunState_IOErrorHealthAndTaskWrite(t *testing.T) {
	env := setupMigration(t)
	defer env.Cleanup()
	ctx, pool := env.Ctx, env.Pool
	migrateUp(t, env.Migrate)
	defer seedRunStateCluster(t, env)()

	q := gen.New(pool)
	upsert := func(vmid int32, name, lock, runState string) gen.Vm {
		t.Helper()
		v, err := q.UpsertVM(ctx, gen.UpsertVMParams{ClusterID: runStateClusterID, NodeID: runStateNodeID,
			Vmid: vmid, Name: name, Type: "qemu", Status: "running", LockState: lock, RunState: runState})
		if err != nil {
			t.Fatalf("UpsertVM %s: %v", name, err)
		}
		return v
	}
	halted := upsert(101, "linux01", "", "io-error")
	upsert(102, "linux02", "backup", "")

	rows, err := q.ListIOErrorGuests(ctx)
	if err != nil {
		t.Fatalf("ListIOErrorGuests: %v", err)
	}
	var names []string
	for _, r := range rows {
		if r.ClusterID == runStateClusterID {
			names = append(names, r.Name)
		}
	}
	if len(names) != 1 || names[0] != "linux01" {
		t.Errorf("ListIOErrorGuests = %v, want [linux01]", names)
	}

	if err := q.UpdateVMStatus(ctx, gen.UpdateVMStatusParams{ID: halted.ID, Status: "running"}); err != nil {
		t.Fatalf("UpdateVMStatus: %v", err)
	}
	if got, err := q.GetVM(ctx, halted.ID); err != nil || got.RunState != "" {
		t.Errorf("after UpdateVMStatus: run_state = %q (err %v), want empty", got.RunState, err)
	}
}

// Proxmox lists a suspended container as stopped, so its row keeps the task
// watcher's "suspended" while it is listed stopped on its node; any other
// status, a move, or a VM's row takes the listing.
// Skipped unless NEXARA_TEST_DB_URL names a throwaway database.
func TestUpsertVM_KeepsASuspendedContainerSuspended(t *testing.T) {
	env := setupMigration(t)
	defer env.Cleanup()
	migrateUp(t, env.Migrate)
	defer seedRunStateCluster(t, env)()
	q := gen.New(env.Pool)
	upsert := func(kind, status string, node uuid.UUID) gen.Vm {
		t.Helper()
		v, err := q.UpsertVM(env.Ctx, gen.UpsertVMParams{ClusterID: runStateClusterID, NodeID: node,
			Vmid: 200, Name: "linux03", Type: kind, Status: status})
		if err != nil {
			t.Fatalf("UpsertVM: %v", err)
		}
		return v
	}
	for _, tt := range []struct {
		name, kind, listed string
		node               uuid.UUID
		want               string
	}{
		{"a container listed stopped", "lxc", "stopped", runStateNodeID, "suspended"},
		{"a container listed running", "lxc", "running", runStateNodeID, "running"},
		{"a container listed stopped on another node", "lxc", "stopped", runStateNode2ID, "stopped"},
		{"a VM listed stopped", "qemu", "stopped", runStateNodeID, "stopped"},
	} {
		row := upsert(tt.kind, "running", runStateNodeID)
		if err := q.UpdateVMStatus(env.Ctx, gen.UpdateVMStatusParams{ID: row.ID, Status: "suspended"}); err != nil {
			t.Fatalf("UpdateVMStatus: %v", err)
		}
		if got := upsert(tt.kind, tt.listed, tt.node).Status; got != tt.want {
			t.Errorf("%s: status = %q, want %q", tt.name, got, tt.want)
		}
	}
}
