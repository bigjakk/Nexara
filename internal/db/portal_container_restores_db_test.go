package db

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	gen "github.com/bigjakk/nexara/internal/db/generated"
)

// TestPortalContainerRestores: what the statements do for a customer's container. Its VMID is held while its
// restore runs, or has left it gone or unknown, and nothing but staff ends that handover; staff's Resolve ends
// the review only when told to, its backups are read as a container's, and the older schema knows failed_gone
// as failed_unknown. Not parallel: shared schema. Skipped without NEXARA_TEST_DB_URL.
func TestPortalContainerRestores(t *testing.T) {
	env := setupMigration(t)
	defer env.Cleanup()
	migrateUp(t, env.Migrate)
	ctx, pool, q := env.Ctx, env.Pool, gen.New(env.Pool)

	owner := uuid.MustParse("19000000-0000-4000-8000-000000000001")
	cluster := uuid.MustParse("19000000-0000-4000-8000-0000000000c1")
	other := uuid.MustParse("19000000-0000-4000-8000-0000000000c2")
	server := uuid.MustParse("19000000-0000-4000-8000-0000000000e1")
	const uid = "aaaaaaaaaaaaaaaaaaaa"
	purge := func() {
		pctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = pool.Exec(pctx, `DELETE FROM pbs_servers WHERE id = $1`, server)
		_, _ = pool.Exec(pctx, `DELETE FROM clusters WHERE id = ANY($1)`, []uuid.UUID{cluster, other})
		_, _ = pool.Exec(pctx, `DELETE FROM users WHERE id = $1`, owner)
	}
	purge()
	defer purge()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("exec %q: %v", sql, err)
		}
	}
	exec(`INSERT INTO users (id, email, password_hash) VALUES ($1, 'portal-containers-a@example.com', '')`, owner)
	for i, id := range []uuid.UUID{cluster, other} {
		exec(`INSERT INTO clusters (id, name, api_url, token_id, token_secret_encrypted)
		      VALUES ($1, $2, 'https://invalid.local', 'tok', 'enc')`, id, fmt.Sprintf("portal-containers-%d", i))
	}
	// The machine of a VMID, and its newest restore.
	ids, restores := map[int]uuid.UUID{}, map[int]uuid.UUID{}
	machine := func(in uuid.UUID, vmid int, kind string, flagged, detached bool) {
		t.Helper()
		ids[vmid] = uuid.New()
		exec(`INSERT INTO portal_machines (id, cluster_id, vmid, guest_type, pve_uid, guest_first_seen, owner_id, restore_attention_at, detached_at, tenure_started_at)
		      VALUES ($1, $2, $3, $4, $5, now(), $6, CASE WHEN $7 THEN now() END, CASE WHEN $8 THEN now() END, now() - interval '1 day')`,
			ids[vmid], in, vmid, kind, uid, owner, flagged, detached)
	}
	age := time.Hour
	restore := func(vmid int, state, outcome string, resolved bool) {
		t.Helper()
		restores[vmid], age = uuid.New(), age-time.Minute
		exec(`INSERT INTO portal_restores (id, machine_id, backup_id, backup_time, volid, node, state, outcome, created_at, resolved_at, before)
		      VALUES ($1, $2, gen_random_uuid(), now(), 'store01:backup/x', 'pve-01', $3, $4, now() - $5::interval, CASE WHEN $6 THEN now() END,
		              '{"facts": {"disks": {"rootfs": {"storage": "store01"}}}}')`,
			restores[vmid], ids[vmid], state, outcome, age, resolved)
	}
	for _, m := range []struct {
		vmid              int
		kind              string
		state, outcome    string
		flagged, detached bool
	}{
		{301, "lxc", "failed", "failed_gone", true, false},
		{302, "lxc", "failed", "failed_unknown", true, false},
		{303, "lxc", "running", "", false, false},
		{304, "lxc", "failed", "failed_gone", true, false}, // resolved, and restored since
		{305, "lxc", "failed", "failed_locked", true, false},
		{306, "lxc", "failed", "failed_gone", false, false}, // resolved
		{307, "lxc", "failed", "failed_gone", true, true},
		{308, "qemu", "failed", "failed_unknown", true, false},
		{309, "qemu", "failed", "failed_unknown", true, false},
	} {
		machine(cluster, m.vmid, m.kind, m.flagged, m.detached)
		restore(m.vmid, m.state, m.outcome, m.vmid == 304 || m.vmid == 306)
	}
	restore(304, "done", "restored", false)
	machine(other, 401, "lxc", true, false)
	restore(401, "failed", "failed_gone", false)
	gone := restores[301]

	t.Run("the VMIDs held for a customer's container", func(t *testing.T) {
		rows, err := q.ListHeldPortalVMIDs(ctx, cluster)
		if err != nil {
			t.Fatal(err)
		}
		got := map[int32]bool{} // to whether it is being restored now
		for _, r := range rows {
			got[r.Vmid] = r.Restoring
		}
		if want := (map[int32]bool{301: false, 302: false, 303: true}); !maps.Equal(got, want) {
			t.Errorf("held %v, want %v", got, want)
		}
	})

	t.Run("a destroy or another guest ends the handover, but not while a container's restore keeps it", func(t *testing.T) {
		statements := []func(vmid int) bool{ // whether the record was detached
			func(vmid int) bool {
				_, err := q.DetachPortalMachineOfDestroyedGuest(ctx, gen.DetachPortalMachineOfDestroyedGuestParams{
					ClusterID: cluster, Vmid: int32(vmid), StartedAt: time.Now().Add(time.Hour)}) //nolint:gosec // the test's own
				return err == nil
			},
			func(vmid int) bool {
				_, err := q.DetachPortalMachineByGuest(ctx, gen.DetachPortalMachineByGuestParams{ClusterID: cluster, Vmid: int32(vmid)}) //nolint:gosec // the test's own
				return err == nil
			},
			func(vmid int) bool {
				var seen time.Time
				_ = pool.QueryRow(ctx, `SELECT guest_first_seen FROM portal_machines WHERE id = $1`, ids[vmid]).Scan(&seen)
				n, _ := q.DetachPortalMachine(ctx, gen.DetachPortalMachineParams{ID: ids[vmid], ExpectedPveUid: uid, ExpectedFirstSeen: seen})
				return n == 1
			},
		}
		for i, detach := range statements {
			for _, vmid := range []int{301, 302, 303} {
				if detach(vmid) {
					t.Errorf("statement %d ended the handover of %d", i, vmid)
				}
			}
			if vmid := []int{309, 305, 306}[i]; !detach(vmid) { // a VM, a container that is still there, and a resolved one
				t.Errorf("statement %d kept the handover of %d", i, vmid)
			}
		}
	})

	t.Run("the identity check knows an earlier owner's restore, and staff the storage", func(t *testing.T) {
		exec(`UPDATE portal_machines SET tenure_started_at = now() WHERE id = $1`, ids[302])
		kept, err := q.GetPortalRestoreState(ctx, ids[302])
		own, _ := q.GetPortalRestoreState(ctx, ids[304])
		if err != nil || kept.Outcome != "failed_unknown" || !kept.FormerOwners || own.Outcome != "restored" || own.FormerOwners {
			t.Errorf("restores %+v and %+v, %v", kept, own, err)
		}
		recent, err := q.ListRecentPortalRestores(ctx, gen.ListRecentPortalRestoresParams{MachineID: ids[301], MaxRows: 5})
		if err != nil || len(recent) != 1 || recent[0].ContainerStorage != "store01" {
			t.Errorf("recent %+v, %v", recent, err)
		}
	})

	// The uid a restored guest has until its restore ends is not its own, and only the create lock tells: a node's
	// own list, which has no uid, does not clear that lock.
	t.Run("a guest's create lock ends with its temporary uid", func(t *testing.T) {
		node := uuid.New()
		exec(`INSERT INTO nodes (id, cluster_id, name) VALUES ($1, $2, 'pve-01')`, node, cluster)
		list := func(lock string) {
			if _, err := q.UpsertVM(ctx, gen.UpsertVMParams{ClusterID: cluster, NodeID: node, Vmid: 301, Type: "lxc", LockState: lock}); err != nil {
				t.Fatal(err)
			}
		}
		listed := func(uid, lock string) {
			if _, err := q.SetVMIdentity(ctx, gen.SetVMIdentityParams{ClusterID: cluster, Vmid: 301, Uid: uid, LockState: lock}); err != nil {
				t.Fatal(err)
			}
		}
		is := func(uid, lock string) {
			t.Helper()
			rows, err := q.ListPortalAdminMachines(ctx, []uuid.UUID{cluster})
			i := slices.IndexFunc(rows, func(r gen.ListPortalAdminMachinesRow) bool { return r.Vmid == 301 })
			if err != nil || i < 0 || rows[i].GuestUid.String != uid || rows[i].GuestLock != lock || rows[i].RestoreState != "failed" || rows[i].RestoreOutcome != "failed_gone" {
				t.Fatalf("staff's list %+v, %v, want uid %q with lock %q and the restore", rows, err, uid, lock)
			}
		}
		list("create")
		listed("bbbbbbbbbbbbbbbbbbbb", "create")
		list("")
		list("backup") // a backup that starts as the restore ends
		is("bbbbbbbbbbbbbbbbbbbb", "create")
		listed(uid, "create") // the guest's own uid, with the lock still on it
		listed(uid, "")
		list("")
		is(uid, "")
	})

	t.Run("resolve ends the review only when the container is confirmed with it", func(t *testing.T) {
		for _, tt := range []struct {
			vmid      int
			confirmed bool
		}{{304, false}, {301, true}} {
			exec(`UPDATE portal_machines SET review_needed_at = now() WHERE id = $1`, ids[tt.vmid])
			if _, err := q.ResolvePortalRestore(ctx, gen.ResolvePortalRestoreParams{ID: restores[tt.vmid], MachineID: ids[tt.vmid],
				UserID: pgtype.UUID{Bytes: owner, Valid: true}, Confirmed: tt.confirmed}); err != nil {
				t.Fatalf("resolve %d: %v", tt.vmid, err)
			}
			var flagged, review, confirmed bool
			if err := pool.QueryRow(ctx, `SELECT restore_attention_at IS NOT NULL, review_needed_at IS NOT NULL, identity_confirmed_at IS NOT NULL
				FROM portal_machines WHERE id = $1`, ids[tt.vmid]).Scan(&flagged, &review, &confirmed); err != nil {
				t.Fatal(err)
			}
			if flagged || review == tt.confirmed || confirmed != tt.confirmed {
				t.Errorf("%d: flagged %v, in review %v, confirmed %v after a resolve with confirmed %v", tt.vmid, flagged, review, confirmed, tt.confirmed)
			}
		}
	})

	// VMID 303 is a container here; another cluster of the same datastore, or an earlier guest, had a VM on it.
	t.Run("a container's backups are the ct ones of its VMID", func(t *testing.T) {
		ctime := time.Now().Add(-2 * time.Hour).Unix()
		exec(`INSERT INTO pbs_servers (id, name, api_url, token_id, token_secret_encrypted) VALUES ($1, 'pbs-test', 'https://invalid.local', 'tok', 'enc')`, server)
		exec(`INSERT INTO pve_backup_listings (cluster_id, storage, node, storage_type, datastore, state, pbs_server_id)
		      VALUES ($1, 'pbs01', '', 'pbs', 'datastore01', 'registered_pbs', $2)`, cluster, server)
		for i, s := range []struct{ kind, id string }{{"ct", "303"}, {"vm", "303"}, {"ct", "308"}, {"vm", "308"}} {
			exec(`INSERT INTO pbs_snapshots (pbs_server_id, datastore, backup_type, backup_id, backup_time, size, comment)
			      VALUES ($1, 'datastore01', $2, $3, $4, 1024, 'portal backup')`, server, s.kind, s.id, ctime+int64(i))
		}
		kinds := map[int32]string{}
		records, err := q.ListPortalBackupRecords(ctx, cluster)
		for _, r := range records {
			kinds[r.Vmid] = r.GuestType
		}
		if err != nil || kinds[303] != "lxc" || kinds[308] != "qemu" {
			t.Errorf("records %v, %v, want both kinds", kinds, err)
		}
		candidates, err := q.ListPortalBackupPBSCandidates(ctx, gen.ListPortalBackupPBSCandidatesParams{ClusterID: cluster, Storages: []string{"pbs01"},
			Scopes: []byte(`[{"vmid": 303, "guest_type": "lxc", "since": 0}, {"vmid": 308, "guest_type": "qemu", "since": 0}]`)})
		if err != nil || len(candidates) != 2 || candidates[0].BackupTime != ctime+3 || candidates[1].BackupTime != ctime {
			t.Errorf("candidates %+v, %v, want the container's ct snapshot and the VM's vm one", candidates, err)
		}
		noted, err := q.ListPortalBackupNotedVolumes(ctx, gen.ListPortalBackupNotedVolumesParams{ClusterID: cluster, Storage: "pbs01", Vmid: 303, BackupType: "ct"})
		if err != nil || len(noted) != 1 || noted[0].BackupTime != ctime {
			t.Errorf("noted %+v, %v, want the ct snapshot", noted, err)
		}

		// Two backups made in the portal, each with the facts of one kind of guest.
		made := map[string]uuid.UUID{}
		for i, kind := range []string{"lxc", "qemu"} {
			made[kind] = uuid.New()
			volid, at := "pbs01:backup/"+kind, ctime+int64(i)
			exec(`INSERT INTO portal_backups (id, machine_id, cluster_id, vmid, node, storage, volid, ctime, size, state)
			      VALUES ($1, $2, $3, 303, 'pve-01', 'pbs01', $4, $5, 1024, 'present')`, made[kind], ids[303], cluster, volid, at)
			exec(`INSERT INTO backup_facts (cluster_id, node, storage, volid, ctime, size, state, uid, guest_type)
			      VALUES ($1, '', 'pbs01', $2, $3, 1024, 'ok', $4, $5)`, cluster, volid, at, uid, kind)
		}
		listed, err := q.ListPortalBackupsOfMachine(ctx, gen.ListPortalBackupsOfMachineParams{MachineID: ids[303], States: []string{"present"}})
		if err != nil || len(listed) != 1 || listed[0].ID != made["lxc"] {
			t.Errorf("listed %+v, %v, want only the container's", listed, err)
		}
		for kind, id := range made {
			row, err := q.GetPortalBackupForDelete(ctx, gen.GetPortalBackupForDeleteParams{ID: id, MachineID: ids[303]})
			if err != nil || row.Verified != (kind == "lxc") {
				t.Errorf("the backup of a %s verified %v for a container, %v", kind, row.Verified, err)
			}
		}
		// The second one's time is a vm snapshot's: no backup of this container is there.
		missing, err := q.ListGonePortalBackups(ctx, time.Now().Add(time.Hour))
		if err != nil || len(missing) != 1 || missing[0] != made["qemu"] {
			t.Errorf("gone %v, %v, want only the one with no ct snapshot", missing, err)
		}
		for _, vmid := range []int{303, 304, 308} { // the owner's: two containers and a VM
			exec(`INSERT INTO portal_backups (machine_id, cluster_id, vmid, node, storage, state) VALUES ($1, $2, $3, 'pve-01', 'pbs01', 'running')`, ids[vmid], cluster, vmid)
		}
		if n, err := q.CountOpenContainerBackupsOfOwner(ctx, gen.CountOpenContainerBackupsOfOwnerParams{ClusterID: cluster,
			OwnerID: pgtype.UUID{Bytes: owner, Valid: true}}); err != nil || n != 2 {
			t.Errorf("the owner's containers have %d backups open, %v, want 2", n, err)
		}
		facts, err := q.ListBackupFactsCandidatesInPBS(ctx, cluster)
		types := map[string]bool{}
		for _, f := range facts {
			types[f.BackupType] = true
		}
		if err != nil || !types["ct"] || !types["vm"] {
			t.Errorf("facts kept for %v, %v, want both kinds", types, err)
		}
	})

	t.Run("the older schema calls failed_gone failed_unknown", func(t *testing.T) {
		before, version, _ := migrationByName(t, "portal_container_restores")
		outcome := func() (s string) {
			t.Helper()
			if err := pool.QueryRow(ctx, `SELECT outcome FROM portal_restores WHERE id = $1`, gone).Scan(&s); err != nil {
				t.Fatal(err)
			}
			return s
		}
		if err := env.Migrate.Migrate(before); err != nil {
			t.Fatalf("migrate to %d: %v", before, err)
		}
		if got := outcome(); got != "failed_unknown" {
			t.Errorf("after the down: %q", got)
		}
		if _, err := pool.Exec(ctx, `UPDATE portal_restores SET outcome = 'failed_gone' WHERE id = $1`, gone); err == nil {
			t.Error("the older schema took failed_gone")
		}
		if err := env.Migrate.Migrate(version); err != nil {
			t.Fatalf("migrate to %d: %v", version, err)
		}
		exec(`UPDATE portal_restores SET outcome = 'failed_gone' WHERE id = $1`, gone)
	})
}
