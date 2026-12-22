package db

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	gen "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/portal"
	"github.com/bigjakk/nexara/internal/portalbackup"
	"github.com/bigjakk/nexara/internal/portalmove"
)

// A handover follows its guest only to the identity and VMID the job took it to, and what the
// machine then reads by VMID starts at the move. Skipped without NEXARA_TEST_DB_URL.
func TestPortalMove(t *testing.T) {
	env := setupMigration(t)
	defer env.Cleanup()
	migrateUp(t, env.Migrate)
	ctx, pool, q := env.Ctx, env.Pool, gen.New(env.Pool)

	owner := uuid.MustParse("18900000-0000-4000-8000-000000000001")
	successor := uuid.MustParse("18900000-0000-4000-8000-000000000002")
	src := uuid.MustParse("18900000-0000-4000-8000-0000000000c1")
	dst := uuid.MustParse("18900000-0000-4000-8000-0000000000c2")
	node := uuid.MustParse("18900000-0000-4000-8000-0000000000d1")
	srcNode := uuid.MustParse("18900000-0000-4000-8000-0000000000d2")
	purge := func() {
		pctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		ids := []uuid.UUID{src, dst}
		_, _ = pool.Exec(pctx, `DELETE FROM audit_log WHERE cluster_id = ANY($1)`, ids)
		_, _ = pool.Exec(pctx, `DELETE FROM clusters WHERE id = ANY($1)`, ids)
		_, _ = pool.Exec(pctx, `DELETE FROM removed_clusters WHERE id = ANY($1)`, ids)
		_, _ = pool.Exec(pctx, `DELETE FROM users WHERE id IN ($1, $2)`, owner, successor)
	}
	purge()
	defer purge()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("seed %q: %v", sql, err)
		}
	}
	exec(`INSERT INTO users (id, email, password_hash) VALUES ($1, 'portal-move@example.com', '')`, owner)
	exec(`INSERT INTO users (id, email, password_hash) VALUES ($1, 'portal-move2@example.com', '')`, successor)
	for id, name := range map[uuid.UUID]string{src: "cluster01", dst: "cluster02"} {
		exec(`INSERT INTO clusters (id, name, api_url, token_id, token_secret_encrypted)
			VALUES ($1, $2, 'https://192.0.2.10:8006', 'user@pam!test', 'x')`, id, name)
	}
	for id, cluster := range map[uuid.UUID]uuid.UUID{srcNode: src, node: dst} {
		exec(`INSERT INTO nodes (id, cluster_id, name) VALUES ($1, $2, 'pve-01')`, id, cluster)
	}
	handOver := func(cluster uuid.UUID, vmid int32, uid string) uuid.UUID {
		t.Helper()
		id := uuid.New()
		if err := q.InsertPortalMachine(ctx, gen.InsertPortalMachineParams{
			ID: id, ClusterID: cluster, Vmid: vmid, GuestType: "qemu", PveUid: uid,
			GuestFirstSeen: time.Now().Add(-time.Hour), OwnerID: pgtype.UUID{Bytes: owner, Valid: true},
		}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	guest := func(cluster, node uuid.UUID, vmid int32, uid, lock string, template bool) {
		t.Helper()
		// Made long before any job, as a copy left behind is.
		exec(`INSERT INTO vms (id, cluster_id, node_id, vmid, type, uid, lock_state, template, status, created_at)
			VALUES ($1, $2, $3, $4, 'qemu', $5, $6, $7, 'stopped', now() - interval '1 day')`, uuid.New(), cluster, node, vmid, uid, lock, template)
	}
	// start is Execute's claim of a job, which plans the handover's move with it.
	start := func(machine uuid.UUID, from, to int32) uuid.UUID {
		t.Helper()
		job := uuid.New()
		exec(`INSERT INTO migration_jobs (id, source_cluster_id, target_cluster_id, source_node, vmid, migration_type, status)
			VALUES ($1, $2, $3, 'pve-01', $4, 'cross-cluster', 'pending')`, job, src, dst, from)
		n, err := q.ClaimMigrationJob(ctx, gen.ClaimMigrationJobParams{ID: job, DecidedBy: owner,
			PortalMoveMachineID: pgtype.UUID{Bytes: machine, Valid: true}})
		if err != nil || n != 1 {
			t.Fatalf("claim: %d, %v", n, err)
		}
		if err := q.SetPortalMoveTargetVMID(ctx, gen.SetPortalMoveTargetVMIDParams{JobID: job, Vmid: to}); err != nil {
			t.Fatal(err)
		}
		return job
	}
	// end finishes a job a minute ago, or ago before now, so what is listed now was seen since.
	end := func(job uuid.UUID, status string, ago time.Duration) {
		exec(`UPDATE migration_jobs SET status = $2, completed_at = now() - make_interval(secs => $3) WHERE id = $1`,
			job, status, ago.Seconds())
	}

	// What is listed on each side once the job is over: "" is nothing.
	const own, locked, back, other, template, busy = "own", "locked", "back", "other", "template", "busy"
	const blank, moving = "blank", "moving"
	type moveCase struct {
		name, status, source, there string
		at                          int32 // the VMID it is on, where not the one sent to
		ago                         time.Duration
		restore, occupied, newOwner bool
		leaving                     bool // the occupant has a move of its own
		detached                    bool
		want                        string // the move's state
	}
	cases := []moveCase{
		{name: "completed", status: "completed", there: own, want: "moved"},
		{name: "failed, but the source is locked and it arrived", status: "failed", source: locked, there: own, want: "moved"},
		{name: "failed, and it is still there", status: "failed", source: own, there: own, want: "failed"},
		{name: "cancelled", status: "cancelled", there: own, want: "dropped"},
		{name: "the target is still locked", status: "completed", there: locked, want: "pending"},
		{name: "a template at the VMID", status: "completed", there: template, want: "pending"},
		{name: "another guest at the VMID", status: "failed", there: other, want: "pending"},
		{name: "the identity at another VMID", status: "completed", there: own, at: 990, want: "pending"},
		{name: "a copy left behind and unlocked is no drop", status: "completed", source: own, want: "pending"},
		{name: "the guest came back", status: "completed", source: back, want: "dropped"},
		{name: "the place is taken by one that is leaving", status: "completed", there: own, occupied: true, leaving: true, want: "pending"},
		{name: "a restore is open", status: "completed", there: own, restore: true, want: "pending"},
		{name: "the place is taken", status: "completed", there: own, occupied: true, want: "failed"},
		{name: "the owner changed", status: "completed", there: own, newOwner: true, want: "failed"},
		{name: "detached meanwhile", status: "completed", there: own, detached: true, want: "failed"},
		{name: "never arrived", status: "failed", ago: 2 * time.Hour, want: "failed"},
		{name: "still being sent after an hour", status: "failed", source: locked, there: locked, ago: 2 * time.Hour, want: "pending"},
		{name: "refused: another lock holds the source", status: "failed", source: busy, ago: 5 * time.Minute, want: "dropped"},
		{name: "the source row has no identity yet", status: "failed", source: blank, there: own, want: "pending"},
		{name: "the source is still sending", status: "failed", source: moving, there: own, want: "pending"},
		{name: "arrived and being backed up", status: "completed", there: busy, want: "moved"},
		{name: "the copy left behind was unlocked", status: "completed", source: own, there: locked, want: "pending"},
	}
	machines := make([]uuid.UUID, len(cases))
	jobs := make([]uuid.UUID, len(cases))
	for i, c := range cases {
		from, to, uid := int32(100+i), int32(200+i), "uid-"+c.name
		machines[i] = handOver(src, from, uid)
		jobs[i] = start(machines[i], from, to)
		ago := c.ago
		if ago == 0 {
			ago = time.Minute
		}
		end(jobs[i], c.status, ago)
		switch c.source {
		case own:
			guest(src, srcNode, from, uid, "", false)
		case locked:
			guest(src, srcNode, from, uid, "migrate", false)
		case busy:
			guest(src, srcNode, from, uid, "backup", false)
		case blank:
			guest(src, srcNode, from, "", "", false)
		case moving:
			guest(src, srcNode, from, uid, "migrate", false)
			exec(`UPDATE vms SET status = 'running' WHERE cluster_id = $1 AND vmid = $2`, src, from)
		case back:
			guest(src, srcNode, from, uid, "", false)
			exec(`UPDATE vms SET created_at = now() WHERE cluster_id = $1 AND vmid = $2`, src, from)
		}
		if c.at != 0 {
			to = c.at
		}
		switch c.there {
		case own:
			guest(dst, node, to, uid, "", false)
		case locked:
			guest(dst, node, to, uid, "migrate", false)
		case busy:
			guest(dst, node, to, uid, "backup", false)
		case other:
			guest(dst, node, to, "uid-other", "", false)
		case template:
			guest(dst, node, to, uid, "", true)
		}
		if c.restore {
			exec(`INSERT INTO portal_restores (machine_id, backup_id, backup_time, volid, node, state)
				VALUES ($1, gen_random_uuid(), now(), 'store01:backup/x', 'pve-01', 'running')`, machines[i])
		}
		if c.occupied {
			occupant := handOver(dst, to, "uid-occupant")
			if c.leaving {
				exec(`WITH j AS (INSERT INTO migration_jobs (source_cluster_id, target_cluster_id, source_node, vmid, migration_type, status, heartbeat_at)
						VALUES ($1, $2, 'pve-01', $3, 'cross-cluster', 'migrating', now()) RETURNING id)
					INSERT INTO portal_moves (job_id, machine_id, owner_id, pve_uid, target_cluster_id, decided_by)
					SELECT id, $4, $5, 'uid-occupant', $2, $5 FROM j`, dst, src, to, occupant, owner)
			}
		}
		if c.newOwner {
			exec(`UPDATE portal_machines SET owner_id = $2 WHERE id = $1`, machines[i], successor)
		}
		if c.detached {
			exec(`UPDATE portal_machines SET detached_at = now() WHERE id = $1`, machines[i])
		}
	}

	// Another guest's row on the VMID of the one that comes back, from while it was away.
	came := slices.IndexFunc(cases, func(c moveCase) bool { return c.source == back })
	exec(`INSERT INTO audit_log (cluster_id, resource_type, resource_id, action, details, created_at, vmid)
		VALUES ($1, 'vm', 'x', 'start', '{}', now() - interval '30 seconds', $2)`, src, 100+came)
	exec(`UPDATE portal_machines SET tenure_started_at = now() - interval '1 hour' WHERE id = $1`, machines[came])

	// While the first is on its way: neither way of hearing the source copy is gone ends the
	// handover, the portal's own check does not, and a restore over where it goes marks it.
	m := machines[0]
	rec, err := q.LockPortalMoveMachine(ctx, m)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := q.DetachPortalMachineByGuest(ctx, gen.DetachPortalMachineByGuestParams{ClusterID: src, Vmid: 100}); err == nil {
		t.Error("deleting the source copy ended a handover that is moving")
	}
	if _, err := q.DetachPortalMachineOfDestroyedGuest(ctx, gen.DetachPortalMachineOfDestroyedGuestParams{
		ClusterID: src, Vmid: 100, StartedAt: time.Now().Add(time.Minute)}); err == nil {
		t.Error("the source copy's destroy ended a handover that is moving")
	}
	if n, err := q.DetachPortalMachine(ctx, gen.DetachPortalMachineParams{ID: m, ExpectedPveUid: rec.PveUid, ExpectedFirstSeen: rec.GuestFirstSeen}); err != nil || n != 0 {
		t.Errorf("the identity check ended a handover that is moving: %d, %v", n, err)
	}
	if ids, err := q.MarkPortalMachineRestored(ctx, gen.MarkPortalMachineRestoredParams{
		ClusterID: dst, Vmid: 200, FinishedAt: time.Now().Add(time.Minute)}); err != nil || !slices.Equal(ids, []uuid.UUID{m}) {
		t.Errorf("a restore over a guest that is moving marked %v, %v", ids, err)
	}
	eng := portalbackup.New(q, portalbackup.PoolTx(pool, q), backupClaimSettings{new(int)}, nil, nil, nil)
	claimRefused := func(found portalbackup.Found) string {
		_, _, err := eng.Claim(ctx, portalbackup.StartRequest{MachineID: m, Actor: portalbackup.Actor{UserID: owner}}, found)
		var ref *portalbackup.Refusal
		if !errors.As(err, &ref) {
			t.Fatalf("claim: %v", err)
		}
		return ref.Code
	}
	if got := claimRefused(portalbackup.Found{ClusterID: src, VMID: 100}); got != portalbackup.CodeMachineBusy {
		t.Errorf("a backup of a machine that is moving: %q", got)
	}
	// Moved on: the earlier move of a machine gives way to a new claim once its job is over.
	again := start(machines[6], 106, 306)
	var states string
	if err := pool.QueryRow(ctx, `SELECT string_agg(state || ':' || reason, ',' ORDER BY created_at) FROM portal_moves WHERE machine_id = $1`,
		machines[6]).Scan(&states); err != nil || states != "dropped:superseded,pending:" {
		t.Errorf("a second claim left %q, %v", states, err)
	}
	jobs[6] = again
	// A job Proxmox never started gives its move up, but not one whose claim took an earlier
	// move's place: that one's transfer may be what is running.
	for job, want := range map[uuid.UUID]string{again: "pending", start(handOver(src, 181, "uid-refused"), 181, 281): "dropped"} {
		if err := q.DropPortalMoveOfJob(ctx, job); err != nil {
			t.Fatal(err)
		}
		var got string
		if err := pool.QueryRow(ctx, `SELECT state FROM portal_moves WHERE job_id = $1`, job).Scan(&got); err != nil || got != want {
			t.Errorf("a job that never started: its move is %q, %v, want %q", got, err, want)
		}
	}
	// Neither a completed job's move nor a running one's gives way.
	start(machines[4], 104, 304)
	start(machines[6], 106, 406)
	var kept string
	if err := pool.QueryRow(ctx, `SELECT string_agg(state, ',' ORDER BY state) FROM portal_moves WHERE machine_id = ANY($1)`,
		[]uuid.UUID{machines[4], machines[6]}).Scan(&kept); err != nil || kept != "dropped,pending,pending" {
		t.Errorf("after claims over a completed and a running move: %q, %v", kept, err)
	}
	// What the portal reads of a machine while its move is pending: nothing once the job is
	// over, which a running one whose instance stopped beating is too.
	silent := handOver(src, 180, "uid-silent")
	guest(src, srcNode, 180, "uid-silent", "", false)
	start(silent, 180, 280)
	reads := func(machine uuid.UUID) portal.State {
		t.Helper()
		a, err := portal.Load(ctx, q, owner, machine)
		if err != nil {
			t.Fatal(err)
		}
		return a.State
	}
	if got := reads(silent); got != portal.Available {
		t.Errorf("while the job runs: %q", got)
	}
	exec(`UPDATE migration_jobs SET heartbeat_at = now() - interval '5 minutes' WHERE vmid = 180 AND source_cluster_id = $1`, src)
	if got := reads(silent); got != portal.Unavailable {
		t.Errorf("after the job stopped beating: %q", got)
	}
	unlocked := slices.IndexFunc(cases, func(c moveCase) bool { return c.source == own && c.status == "completed" })
	if got := reads(machines[unlocked]); got != portal.Unavailable {
		t.Errorf("after the job completed: %q", got)
	}
	// A record with an hour of tenure behind it.
	exec(`UPDATE portal_machines SET created_at = created_at - interval '1 hour', tenure_started_at = now() - interval '1 hour' WHERE id = $1`, m)

	mover := portalmove.New(pool, q, nil, slog.New(slog.DiscardHandler))
	if held, err := mover.SettleFor(ctx, dst, 200); err != nil || held {
		t.Errorf("an arrived guest is still held: %v, %v", held, err)
	}
	if held, err := mover.SettleFor(ctx, src, 104); err != nil || !held {
		t.Errorf("a move not yet arrived holds nothing: %v, %v", held, err)
	}
	mover.Run(ctx)
	mover.Run(ctx) // a second pass repeats nothing
	for i, c := range cases {
		var cluster uuid.UUID
		var vmid, audits int
		var movedAt, review pgtype.Timestamptz
		var state string
		if err := pool.QueryRow(ctx, `SELECT m.cluster_id, m.vmid, m.moved_at, m.review_needed_at, pm.state,
			(SELECT count(*) FROM audit_log a WHERE a.resource_id = m.id::text AND a.action LIKE 'portal_machine_move%')
			FROM portal_machines m JOIN portal_moves pm ON pm.machine_id = m.id WHERE pm.job_id = $1`, jobs[i]).
			Scan(&cluster, &vmid, &movedAt, &review, &state, &audits); err != nil {
			t.Fatal(err)
		}
		want := c.want
		wantCluster, wantVMID, wantAudits := src, 100+i, 0
		if want == "moved" {
			wantCluster, wantVMID = dst, 200+i
		}
		if want == "moved" || want == "failed" || want == "dropped" && c.status == "completed" {
			wantAudits = 2 // one on each cluster
		}
		// A detached record is not marked for review; the one restored over already was.
		wantReview := want == "failed" && !c.detached || i == 0
		if state != want || cluster != wantCluster || vmid != wantVMID || movedAt.Valid != (want == "moved" || want == "dropped" && c.status == "completed") ||
			review.Valid != wantReview || audits != wantAudits {
			t.Errorf("%s: %s, on the target %v, VMID %d, moved %v, review %v, %d audit rows", c.name,
				state, cluster == dst, vmid, movedAt.Valid, review.Valid, audits)
		}
	}
	returned, err := portal.Load(ctx, q, owner, machines[came])
	if err != nil {
		t.Fatal(err)
	}
	theirs, err := q.ListPortalActivity(ctx, gen.ListPortalActivityParams{
		MachineID: machines[came], ClusterID: pgtype.UUID{Bytes: src, Valid: true}, Vmid: pgtype.Int4{Int32: int32(100 + came), Valid: true}, //nolint:gosec // a small index
		Actions: []string{"start"}, NativeActions: []string{}, MachineActions: []string{},
		After: returned.HistoryFrom(), MachineAfter: returned.HandedOverAt, RowLimit: 10, Limit: 10,
	})
	if err != nil || len(theirs) != 0 {
		t.Errorf("after the guest came back the feed holds %+v, %v", theirs, err)
	}
	if got := claimRefused(portalbackup.Found{ClusterID: src, VMID: 100}); got != portalbackup.CodeMachineBusy {
		t.Errorf("a claim for where the machine was: %q", got)
	}

	// What holds a new migration: the arrived guest, a row with no identity only if it is newer
	// than the move, and the machine's own place until another guest takes the VMID.
	held := func(cluster uuid.UUID, vmid int) bool {
		t.Helper()
		h, err := q.HasHeldPortalMove(ctx, gen.HasHeldPortalMoveParams{ClusterID: cluster, Vmid: int32(vmid)}) //nolint:gosec // a small VMID
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	named := func(name string) int { return slices.IndexFunc(cases, func(c moveCase) bool { return c.name == name }) }
	if i := named("a restore is open"); !held(dst, 200+i) {
		t.Error("an arrived guest whose move is pending is not held")
	}
	nowhere := named("the identity at another VMID")
	guest(dst, node, int32(200+nowhere), "", "", false) //nolint:gosec // a small VMID
	if held(dst, 200+nowhere) {
		t.Error("an older guest with no identity is held")
	}
	exec(`UPDATE vms SET created_at = now() WHERE cluster_id = $1 AND vmid = $2`, dst, 200+nowhere)
	if !held(dst, 200+nowhere) {
		t.Error("a new guest with no identity yet is not held")
	}
	freed := named("the target is still locked")
	if !held(src, 100+freed) {
		t.Error("the machine's own place is not held")
	}
	guest(src, srcNode, int32(100+freed), "uid-newcomer", "", false) //nolint:gosec // a small VMID
	if held(src, 100+freed) {
		t.Error("a guest that took the freed VMID is held")
	}

	// A source that has not been read says nothing; one whose guests are all on an offline
	// node, or that has none, is read by its nodes.
	leaves := func(vmid int32) uuid.UUID {
		t.Helper()
		uid := fmt.Sprintf("uid-%d", vmid)
		id := handOver(src, vmid, uid)
		end(start(id, vmid, vmid+100), "failed", time.Minute)
		guest(dst, node, vmid+100, uid, "", false)
		return id
	}
	clusterOf := func(machine uuid.UUID) (at uuid.UUID) {
		t.Helper()
		mover.Run(ctx)
		if err := pool.QueryRow(ctx, `SELECT cluster_id FROM portal_machines WHERE id = $1`, machine).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at
	}
	exec(`UPDATE vms SET last_seen_at = now() - interval '1 hour' WHERE cluster_id = $1`, src)
	unread := leaves(600)
	if clusterOf(unread) != src {
		t.Error("moved although the source was not read")
	}
	exec(`UPDATE nodes SET status = 'offline' WHERE id = $1`, srcNode)
	if clusterOf(unread) != dst {
		t.Error("guests of an offline node keep the source unread")
	}
	exec(`DELETE FROM vms WHERE cluster_id = $1`, src)
	if clusterOf(leaves(601)) != dst {
		t.Error("a source with no guests is never read")
	}

	// What an earlier guest left on the new VMID, during the same tenure, stays hidden.
	a, err := portal.Load(ctx, q, owner, m)
	if err != nil || !a.HistoryFrom().After(a.HandedOverAt) || a.ClusterID != dst || a.State != portal.ReviewNeeded {
		t.Fatalf("after the move: %+v %v", a, err)
	}
	earlier := a.HandedOverAt.Add(a.HistoryFrom().Sub(a.HandedOverAt) / 2)
	exec(`INSERT INTO audit_log (cluster_id, resource_type, resource_id, action, details, created_at, vmid)
		VALUES ($1, 'vm', 'x', 'start', '{}', $2, 200)`, dst, earlier)
	exec(`INSERT INTO audit_log (cluster_id, resource_type, resource_id, action, details, created_at)
		VALUES ($1, 'portal_machine', $2, 'portal_member_add', '{}', $3)`, src, m.String(), earlier)
	feed, err := q.ListPortalActivity(ctx, gen.ListPortalActivityParams{
		MachineID: m, ClusterID: pgtype.UUID{Bytes: dst, Valid: true}, Vmid: pgtype.Int4{Int32: 200, Valid: true},
		Actions: []string{"start"}, NativeActions: []string{}, MachineActions: []string{"portal_member_add"},
		After: a.HistoryFrom(), MachineAfter: a.HandedOverAt, RowLimit: 10, Limit: 10,
	})
	if err != nil || len(feed) != 1 || feed[0].Action != "portal_member_add" {
		t.Errorf("feed = %+v, %v; want only the machine's own people row", feed, err)
	}
	if _, err := q.DetachPortalMachineOfDestroyedGuest(ctx, gen.DetachPortalMachineOfDestroyedGuestParams{
		ClusterID: dst, Vmid: 200, StartedAt: earlier}); err == nil {
		t.Error("the earlier guest's destroy detached the moved machine")
	}
	due := time.Now().UTC().Truncate(time.Second)
	exec(`INSERT INTO portal_backups (machine_id, cluster_id, vmid, node, storage, state, key_node, volid, ctime, size, scheduled, due_at)
		VALUES ($1, $2, 100, 'pve-01', 'store01', 'present', 'pve-01', 'store01:backup/x', 1, 1, true, $3)`, m, src, due)
	// Facts that vouch for it, so only its cluster keeps it from being listed.
	exec(`INSERT INTO backup_facts (cluster_id, node, storage, volid, ctime, size, state, uid, guest_type)
		VALUES ($1, 'pve-01', 'store01', 'store01:backup/x', 1, 1, 'ok', $2, 'qemu')`, src, rec.PveUid)
	var backup uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT id FROM portal_backups WHERE machine_id = $1`, m).Scan(&backup); err != nil {
		t.Fatal(err)
	}
	listed, err := q.ListPortalBackupsOfMachine(ctx, gen.ListPortalBackupsOfMachineParams{MachineID: m, States: []string{"present"}})
	if err != nil || len(listed) != 0 {
		t.Errorf("a backup left on the old cluster is listed: %d, %v", len(listed), err)
	}
	if last, err := q.GetLastScheduledPortalBackupDue(ctx, m); err == nil {
		t.Errorf("a slot taken on the old cluster counts: %v", last)
	}
	unrotated, err := q.ListUnrotatedPortalBackups(ctx)
	for _, r := range unrotated {
		if r.MachineID == m {
			t.Error("a backup left on the old cluster is still rotated")
		}
	}
	_, forDelete := q.GetPortalBackupForDelete(ctx, gen.GetPortalBackupForDeleteParams{ID: backup, MachineID: m})
	_, claim := q.ClaimPortalBackupDelete(ctx, gen.ClaimPortalBackupDeleteParams{ID: backup, MachineID: m})
	if err != nil || forDelete == nil || claim == nil {
		t.Errorf("a backup left on the old cluster can be deleted: %v %v %v", err, forDelete, claim)
	}
}
