package db

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	gen "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/portalbackup"
)

type backupClaimSettings struct{ concurrency *int }

func (s backupClaimSettings) BackupLimits(context.Context) (int, int, error) {
	return *s.concurrency, 15, nil
}

// The portal's backup claim against a real database: each cap in turn through Claim (the machine's row
// lock, the cluster's advisory lock, the unique indexes), the due-schedule query with its compare-and-set,
// and the gone query with the facts join that decides what is the portal's. Skipped without NEXARA_TEST_DB_URL.
func TestPortalBackupsMade(t *testing.T) {
	env := setupMigration(t)
	defer env.Cleanup()
	migrateUp(t, env.Migrate)
	ctx, pool, q := env.Ctx, env.Pool, gen.New(env.Pool)

	owner := uuid.MustParse("18500000-0000-4000-8000-000000000001")
	cluster := uuid.MustParse("18500000-0000-4000-8000-0000000000c1")
	server := uuid.MustParse("18500000-0000-4000-8000-0000000000e1")
	machineA := uuid.MustParse("18500000-0000-4000-8000-0000000000a1")
	machineB := uuid.MustParse("18500000-0000-4000-8000-0000000000a2")
	machineC := uuid.MustParse("18500000-0000-4000-8000-0000000000a3")
	const uid = "aaaaaaaaaaaaaaaaaaaa"
	purge := func() {
		pctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = pool.Exec(pctx, `DELETE FROM pbs_servers WHERE id = $1`, server)
		_, _ = pool.Exec(pctx, `DELETE FROM clusters WHERE id = $1`, cluster)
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
	exec(`INSERT INTO users (id, email, password_hash) VALUES ($1, 'portal-backups-a@example.com', '')`, owner)
	exec(`INSERT INTO clusters (id, name, api_url, token_id, token_secret_encrypted)
	      VALUES ($1, 'portal-backups-test', 'https://invalid.local', 'tok', 'enc')`, cluster)
	exec(`INSERT INTO portal_backup_storages (cluster_id, storage, portal_target) VALUES ($1, 'store01', true)`, cluster)
	node := uuid.MustParse("18500000-0000-4000-8000-0000000000d1")
	exec(`INSERT INTO nodes (id, cluster_id, name) VALUES ($1, $2, 'pve-01')`, node, cluster)
	exec(`INSERT INTO storage_pools (cluster_id, node_id, storage, content, enabled) VALUES ($1, $2, 'store01', 'iso,backup', true)`, cluster, node)
	for id, vmid := range map[uuid.UUID]int{machineA: 100, machineB: 101} {
		exec(`INSERT INTO portal_machines (id, cluster_id, vmid, guest_type, pve_uid, guest_first_seen, owner_id)
		      VALUES ($1, $2, $3, 'qemu', $4, now() - interval '30 days', $5)`, id, cluster, vmid, uid, owner)
	}
	exec(`INSERT INTO portal_machines (id, cluster_id, vmid, guest_type, pve_uid, guest_first_seen, detached_at)
	      VALUES ($1, $2, 102, 'qemu', $3, now() - interval '30 days', now())`, machineC, cluster, uid)

	concurrency := 2
	eng := portalbackup.New(q, portalbackup.PoolTx(pool, q), backupClaimSettings{&concurrency}, nil, nil, nil)
	due := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)

	t.Run("the claim's caps, each in turn", func(t *testing.T) {
		steps := []struct {
			name   string
			before func()
			req    portalbackup.StartRequest
			want   string
		}{
			{"claims", func() {}, portalbackup.StartRequest{}, ""},
			{"a second while one is open", func() {}, portalbackup.StartRequest{}, portalbackup.CodeBackupRunning},
			{"a restore is open", func() {
				exec(`UPDATE portal_backups SET state = 'failed' WHERE machine_id = $1`, machineA)
				exec(`INSERT INTO portal_restores (machine_id, backup_id, backup_time, volid, node, state)
				      VALUES ($1, gen_random_uuid(), now(), 'store01:backup/x', 'pve-01', 'running')`, machineA)
			}, portalbackup.StartRequest{}, portalbackup.CodeRestoreRunning},
			{"the third manual backup of the day is the last", func() {
				exec(`DELETE FROM portal_restores WHERE machine_id = $1`, machineA)
				exec(`INSERT INTO portal_backups (machine_id, cluster_id, vmid, node, storage, state) SELECT $1::uuid, $2::uuid, 100, 'pve-01', 'store01', 'failed'
				      FROM generate_series(1, 2)`, machineA, cluster)
			}, portalbackup.StartRequest{}, portalbackup.CodeTooManyBackups},
			{"a scheduled run is not under that cap", func() {
				exec(`UPDATE portal_machines SET backup_schedule = 'daily', backup_hour = 3, backup_next_at = $2 WHERE id = $1`, machineA, due)
			}, portalbackup.StartRequest{DueAt: &due}, ""},
			{"the same slot twice", func() {
				exec(`UPDATE portal_backups SET state = 'failed' WHERE machine_id = $1`, machineA)
			}, portalbackup.StartRequest{DueAt: &due}, portalbackup.CodeSlotGone},
			{"a slot that moved", func() {
				exec(`UPDATE portal_machines SET backup_next_at = $2 WHERE id = $1`, machineA, due.Add(24*time.Hour))
			}, portalbackup.StartRequest{DueAt: &due}, portalbackup.CodeSlotGone},
			{"the cluster's open backups are at the limit", func() {
				exec(`DELETE FROM portal_backups WHERE machine_id = $1`, machineA)
				exec(`INSERT INTO portal_backups (machine_id, cluster_id, vmid, node, storage, state) VALUES ($1, $2, 101, 'pve-01', 'store01', 'running')`, machineB, cluster)
				concurrency = 1
			}, portalbackup.StartRequest{}, portalbackup.CodeBackupsBusy},
			{"a failed restore left only the placeholder with the firewall verified: still held for staff", func() {
				exec(`DELETE FROM portal_backups WHERE machine_id = $1`, machineA)
				exec(`INSERT INTO portal_restores (machine_id, backup_id, backup_time, volid, node, state, outcome, firewall_ok)
				      VALUES ($1, gen_random_uuid(), now(), 'store01:backup/x', 'pve-01', 'failed', 'failed_empty', true)`, machineA)
				exec(`UPDATE portal_machines SET restore_attention_at = now() WHERE id = $1`, machineA)
			}, portalbackup.StartRequest{}, portalbackup.CodeNeedsProvider},
			{"no target storage", func() {
				exec(`UPDATE portal_machines SET restore_attention_at = NULL WHERE id = $1`, machineA)
				exec(`DELETE FROM portal_restores WHERE machine_id = $1`, machineA)
				exec(`UPDATE portal_backup_storages SET portal_target = false WHERE cluster_id = $1`, cluster)
			}, portalbackup.StartRequest{}, portalbackup.CodeBackupsOff},
		}
		for _, s := range steps {
			s.before()
			s.req.MachineID, s.req.Actor = machineA, portalbackup.Actor{UserID: owner}
			_, _, err := eng.Claim(ctx, s.req, portalbackup.Found{ClusterID: cluster, VMID: 100, Node: "pve-01"})
			var ref *portalbackup.Refusal
			got := ""
			if errors.As(err, &ref) {
				got = ref.Code
			} else if err != nil {
				t.Fatalf("%s: %v", s.name, err)
			}
			if got != s.want {
				t.Errorf("%s: answered %q, want %q", s.name, got, s.want)
			}
		}

		// The index is what holds when two claims race past the count.
		exec(`DELETE FROM portal_backups WHERE machine_id = $1`, machineA)
		exec(`INSERT INTO portal_backups (machine_id, cluster_id, vmid, node, storage, state) VALUES ($1, $2, 100, 'pve-01', 'store01', 'starting')`, machineA, cluster)
		_, err := pool.Exec(ctx, `INSERT INTO portal_backups (machine_id, cluster_id, vmid, node, storage, state) VALUES ($1, $2, 100, 'pve-01', 'store01', 'running')`, machineA, cluster)
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != "23505" {
			t.Errorf("two open backups of one machine: %v, want a unique violation", err)
		}
		exec(`DELETE FROM portal_backups WHERE cluster_id = $1`, cluster)
	})

	// The Backups tab offers the target only while it is still a backup storage of the cluster on the guest's node.
	t.Run("the tab's target is the chosen one, while it is a backup storage on the node", func(t *testing.T) {
		live := func(step, want string) {
			t.Helper()
			got, err := q.GetLivePortalBackupTarget(ctx, gen.GetLivePortalBackupTargetParams{ClusterID: cluster, NodeID: node})
			if errors.Is(err, pgx.ErrNoRows) {
				got, err = "", nil
			}
			if err != nil || got != want {
				t.Errorf("%s: %q, %v, want %q", step, got, err, want)
			}
		}
		live("not chosen as the target", "")
		exec(`UPDATE portal_backup_storages SET portal_target = true WHERE cluster_id = $1 AND storage = 'store01'`, cluster)
		live("the target", "store01")
		if got, err := q.GetLivePortalBackupTarget(ctx, gen.GetLivePortalBackupTargetParams{ClusterID: cluster, NodeID: uuid.New()}); !errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("a guest on a node without the target: %q, %v, want no row", got, err)
		}
		// Proxmox lists a storage on every node, disabled on those its nodes setting leaves out; the
		// staff list shows it while one node has it enabled.
		listed := func(step string, missing bool) {
			t.Helper()
			if rows, err := q.ListPortalBackupStorageChoices(ctx, cluster); err != nil || len(rows) != 1 || rows[0].Missing != missing {
				t.Errorf("%s: %+v, %v, want missing %v", step, rows, err, missing)
			}
		}
		node2 := uuid.MustParse("18500000-0000-4000-8000-0000000000d2")
		exec(`INSERT INTO nodes (id, cluster_id, name) VALUES ($1, $2, 'pve-02')`, node2, cluster)
		exec(`INSERT INTO storage_pools (cluster_id, node_id, storage, content, enabled) VALUES ($1, $2, 'store01', 'iso,backup', true)`, cluster, node2)
		exec(`UPDATE storage_pools SET enabled = false WHERE node_id = $1`, node)
		live("a target disabled on the guest's node, enabled on another", "")
		listed("a storage enabled on one node of two", false)
		exec(`UPDATE storage_pools SET enabled = false WHERE cluster_id = $1`, cluster)
		listed("a storage enabled on no node", true)
		exec(`DELETE FROM nodes WHERE id = $1`, node2)
		exec(`UPDATE storage_pools SET enabled = true WHERE cluster_id = $1`, cluster)
		exec(`UPDATE storage_pools SET content = 'iso' WHERE cluster_id = $1`, cluster)
		live("a target that no longer holds backups", "")
		exec(`UPDATE storage_pools SET content = 'iso,backup' WHERE cluster_id = $1`, cluster)
		exec(`UPDATE portal_backup_storages SET portal_target = false WHERE cluster_id = $1`, cluster)
	})

	t.Run("the target moves from one storage to another", func(t *testing.T) {
		exec(`UPDATE portal_backup_storages SET portal_target = false WHERE cluster_id = $1`, cluster)
		exec(`INSERT INTO portal_backup_storages (cluster_id, storage) VALUES ($1, 'store02') ON CONFLICT DO NOTHING`, cluster)
		if err := q.SetPortalBackupTarget(ctx, gen.SetPortalBackupTargetParams{ClusterID: cluster, Target: "store01"}); err != nil {
			t.Fatal(err)
		}
		// Two targets are refused by the index, so a move clears the old one first.
		if err := q.SetPortalBackupTarget(ctx, gen.SetPortalBackupTargetParams{ClusterID: cluster, Target: "store02"}); err == nil {
			t.Error("a second target was accepted")
		}
		if err := q.ClearPortalBackupTarget(ctx, cluster); err != nil {
			t.Fatal(err)
		}
		if err := q.SetPortalBackupTarget(ctx, gen.SetPortalBackupTargetParams{ClusterID: cluster, Target: "store02"}); err != nil {
			t.Fatal(err)
		}
		got, err := q.GetPortalBackupTarget(ctx, cluster)
		if err != nil || got != "store02" {
			t.Errorf("target %q, %v, want store02", got, err)
		}
		exec(`UPDATE portal_backup_storages SET portal_target = false WHERE cluster_id = $1`, cluster)
	})

	t.Run("the due query and its compare-and-set", func(t *testing.T) {
		exec(`UPDATE portal_machines SET backup_schedule = 'daily', backup_next_at = $2 WHERE id = $1`, machineA, due)
		exec(`UPDATE portal_machines SET backup_schedule = 'daily', backup_next_at = now() + interval '1 hour' WHERE id = $1`, machineB)
		exec(`UPDATE portal_machines SET backup_schedule = 'daily', backup_next_at = $2 WHERE id = $1`, machineC, due)
		rows, err := q.ListDuePortalBackupMachines(ctx, time.Now())
		if err != nil || len(rows) != 1 || rows[0].ID != machineA {
			t.Fatalf("due machines %+v, %v, want only the attached one whose slot has come", rows, err)
		}
		next := pgtype.Timestamptz{Time: due.Add(24 * time.Hour), Valid: true}
		if n, err := q.AdvancePortalBackupNext(ctx, gen.AdvancePortalBackupNextParams{ID: machineA, Expected: due.Add(time.Minute), NextAt: next}); err != nil || n != 0 {
			t.Errorf("advanced from a slot that is not the machine's: %d, %v", n, err)
		}
		if n, err := q.AdvancePortalBackupNext(ctx, gen.AdvancePortalBackupNextParams{ID: machineA, Expected: due, NextAt: next}); err != nil || n != 1 {
			t.Errorf("advanced from the slot: %d, %v", n, err)
		}
	})

	t.Run("the gone query and the facts join", func(t *testing.T) {
		exec(`INSERT INTO pbs_servers (id, name, api_url, token_id, token_secret_encrypted) VALUES ($1, 'pbs-test', 'https://invalid.local', 'tok', 'enc')`, server)
		ctime := time.Now().Add(-2 * time.Hour).Unix()
		listing := func(storage, typ, state string) {
			exec(`INSERT INTO pve_backup_listings (cluster_id, storage, node, storage_type, datastore, state, pbs_server_id)
			      VALUES ($1, $2, '', $3, CASE WHEN $3 = 'pbs' THEN 'datastore01' ELSE '' END, $4,
			              CASE WHEN $4 = 'registered_pbs' THEN $5::uuid END)`, cluster, storage, typ, state, server)
		}
		listing("store01", "dir", "listed")
		listing("store02", "dir", "unreadable")
		listing("pbs01", "pbs", "registered_pbs")
		present := func(storage, volid string, ct int64) uuid.UUID {
			id := uuid.New()
			exec(`INSERT INTO portal_backups (id, machine_id, cluster_id, vmid, node, storage, volid, ctime, size, state)
			      VALUES ($1, $2, $3, 100, 'pve-01', $4, $5, $6, 1024, 'present')`, id, machineA, cluster, storage, volid, ct)
			return id
		}
		listed := present("store01", "store01:backup/listed", ctime)
		vanished := present("store01", "store01:backup/vanished", ctime)
		failedListing := present("store02", "store02:backup/unreadable", ctime)
		noListing := present("store03", "store03:backup/nolisting", ctime)
		inPBS := present("pbs01", "pbs01:backup/vm/100/a", ctime)
		goneFromPBS := present("pbs01", "pbs01:backup/vm/100/b", ctime+60)
		exec(`INSERT INTO pve_backup_archives (cluster_id, storage, node, volid, vmid, guest_type, size, ctime)
		      VALUES ($1, 'store01', '', 'store01:backup/listed', 100, 'qemu', 1024, $2)`, cluster, ctime)
		exec(`INSERT INTO pbs_snapshots (pbs_server_id, datastore, backup_type, backup_id, backup_time, size)
		      VALUES ($1, 'datastore01', 'vm', '100', $2, 1024)`, server, ctime)

		gone, err := q.ListGonePortalBackups(ctx, time.Now().Add(time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		want := map[uuid.UUID]bool{vanished: true, goneFromPBS: true}
		if len(gone) != len(want) {
			t.Errorf("gone %v, want the vanished one and the PBS one the listing no longer has", gone)
		}
		for _, id := range gone {
			if !want[id] {
				t.Errorf("%s read as gone: listed %s, failed listing %s, no listing %s, in PBS %s", id, listed, failedListing, noListing, inPBS)
			}
		}
		if recent, err := q.ListGonePortalBackups(ctx, time.Now().Add(-time.Hour)); err != nil || len(recent) != 0 {
			t.Errorf("rows changed within the hour read as gone: %v, %v", recent, err)
		}
		if n, err := q.MarkPortalBackupGone(ctx, vanished); err != nil || n != 1 {
			t.Errorf("marking gone: %d, %v", n, err)
		}

		// What the facts vouch for: ok, the record's uid, a VM. Nothing else is counted or deleted.
		exec(`INSERT INTO backup_facts (cluster_id, node, storage, volid, ctime, size, state, uid, guest_type)
		      VALUES ($1, '', 'store01', 'store01:backup/listed', $2, 1024, 'ok', $3, 'qemu')`, cluster, ctime, uid)
		exec(`INSERT INTO backup_facts (cluster_id, node, storage, volid, ctime, size, state, uid, guest_type)
		      VALUES ($1, '', 'store02', 'store02:backup/unreadable', $2, 1024, 'ok', 'bbbbbbbbbbbbbbbbbbbb', 'qemu')`, cluster, ctime)
		exec(`INSERT INTO backup_facts (cluster_id, node, storage, volid, ctime, size, state, uid, guest_type)
		      VALUES ($1, '', 'store03', 'store03:backup/nolisting', $2, 1024, 'unreadable', '', '')`, cluster, ctime)
		rows, err := q.ListPortalBackupsOfMachine(ctx, gen.ListPortalBackupsOfMachineParams{MachineID: machineA, States: []string{"present"}})
		if err != nil || len(rows) != 1 || rows[0].ID != listed {
			t.Errorf("verified backups %+v, %v, want only the one whose facts are ok under the record's uid", rows, err)
		}

		// A finished backup can only be one whose notes are what the portal's vzdump writes: an archive's
		// notes, a registered PBS snapshot's comment. Another note, another guest and an older time are not.
		since := ctime - 600
		for _, r := range []struct {
			volid, notes string
			vmid         int
			ct           int64
		}{
			{"store01:backup/noted", "portal backup", 100, ctime}, {"store01:backup/other-note", "weekly job", 100, ctime},
			{"store01:backup/other-guest", "portal backup", 101, ctime}, {"store01:backup/too-old", "portal backup", 100, since - 1},
		} {
			exec(`INSERT INTO pve_backup_archives (cluster_id, storage, node, volid, vmid, guest_type, size, ctime, notes)
			      VALUES ($1, 'store01', '', $2, $3, 'qemu', 1024, $4, $5)`, cluster, r.volid, r.vmid, r.ct, r.notes)
		}
		noted, err := q.ListPortalBackupNotedVolumes(ctx, gen.ListPortalBackupNotedVolumesParams{ClusterID: cluster, Storage: "store01", Vmid: 100, Since: since, BackupType: "vm"})
		if err != nil || len(noted) != 1 || noted[0].Volid != "store01:backup/noted" || noted[0].Node != "" {
			t.Errorf("noted archives %+v, %v, want only the one with the portal's notes of this guest in the window", noted, err)
		}
		exec(`INSERT INTO pbs_snapshots (pbs_server_id, datastore, backup_type, backup_id, backup_time, size, comment)
		      VALUES ($1, 'datastore01', 'vm', '100', $2, 1024, 'portal backup'), ($1, 'datastore01', 'vm', '100', $3, 1024, 'weekly job')`, server, ctime+30, ctime+60)
		notedPBS, err := q.ListPortalBackupNotedVolumes(ctx, gen.ListPortalBackupNotedVolumesParams{ClusterID: cluster, Storage: "pbs01", Vmid: 100, Since: since, BackupType: "vm"})
		if err != nil || len(notedPBS) != 1 || notedPBS[0].BackupID != "100" || notedPBS[0].BackupTime != ctime+30 || notedPBS[0].Volid != "" {
			t.Errorf("noted PBS snapshots %+v, %v, want only the one commented as the portal's", notedPBS, err)
		}
	})

	t.Run("a restore waits for a backup the portal just deleted, not one found gone", func(t *testing.T) {
		for _, c := range []struct {
			volid, failure string
			deleting       bool
		}{{"store01:backup/deleted-by-portal", "", true}, {"store01:backup/found-gone", "gone", false}} {
			exec(`INSERT INTO portal_backups (id, machine_id, cluster_id, vmid, node, storage, volid, ctime, size, state, failure)
			      VALUES ($1, $2, $3, 101, 'pve-01', 'store01', $4, 1, 1024, 'deleted', $5)`, uuid.New(), machineB, cluster, c.volid, c.failure)
			row, err := q.GetPortalBackupBlocksRestore(ctx, gen.GetPortalBackupBlocksRestoreParams{MachineID: machineB, Storage: "store01", KeyNode: "", Volid: c.volid})
			if err != nil || row.BackupDeleting != c.deleting {
				t.Errorf("%s: deleting %v, %v, want %v", c.volid, row.BackupDeleting, err, c.deleting)
			}
		}
	})
}
