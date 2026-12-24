package db

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	gen "github.com/bigjakk/nexara/internal/db/generated"
)

// TestPortalStaffQueries: the staff statements of a handed-over machine. The identity check's detach and
// review-mark apply only to the record Load read (a staff confirm-identity in between is not undone); confirm
// needs review; limits keep what is not sent; the list is scoped by cluster; the user counts follow
// ownership and membership. Skipped without NEXARA_TEST_DB_URL.
func TestPortalStaffQueries(t *testing.T) {
	env := setupMigration(t)
	defer env.Cleanup()
	migrateUp(t, env.Migrate)
	ctx, pool, q := env.Ctx, env.Pool, gen.New(env.Pool)

	owner := uuid.MustParse("17800000-0000-4000-8000-000000000001")
	member := uuid.MustParse("17800000-0000-4000-8000-000000000002")
	other := uuid.MustParse("17800000-0000-4000-8000-000000000003")
	c1 := uuid.MustParse("17800000-0000-4000-8000-0000000000c1")
	c2 := uuid.MustParse("17800000-0000-4000-8000-0000000000c2")
	m1 := uuid.MustParse("17800000-0000-4000-8000-0000000000a1")
	m2 := uuid.MustParse("17800000-0000-4000-8000-0000000000a2")
	seen := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

	purge := func() {
		pctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = pool.Exec(pctx, `DELETE FROM clusters WHERE id = ANY($1)`, []uuid.UUID{c1, c2})
		_, _ = pool.Exec(pctx, `DELETE FROM users WHERE id = ANY($1)`, []uuid.UUID{owner, member, other})
	}
	purge()
	defer purge()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("seed %q: %v", sql, err)
		}
	}
	for i, id := range []uuid.UUID{owner, member, other} {
		exec(`INSERT INTO users (id, email, password_hash) VALUES ($1, $2, '')`, id, "portal-staff-"+string(rune('a'+i))+"@example.com")
	}
	for i, id := range []uuid.UUID{c1, c2} {
		exec(`INSERT INTO clusters (id, name, api_url, token_id, token_secret_encrypted)
		      VALUES ($1, $2, 'https://invalid.local', 'tok', 'enc')`, id, "portal-staff-test-"+string(rune('a'+i)))
	}
	insert := func(id, cluster uuid.UUID, vmid int32, name string) {
		t.Helper()
		if err := q.InsertPortalMachine(ctx, gen.InsertPortalMachineParams{
			ID: id, ClusterID: cluster, Vmid: vmid, GuestType: "qemu", PveUid: "u1", GuestFirstSeen: seen,
			OwnerID: pgtype.UUID{Bytes: owner, Valid: true}, SnapshotLimit: 3, PeopleLimit: 5, DisplayName: name,
		}); err != nil {
			t.Fatalf("InsertPortalMachine: %v", err)
		}
	}
	insert(m1, c1, 201, "linux01")
	insert(m2, c2, 202, "")
	exec(`INSERT INTO portal_machine_users (machine_id, user_id, permissions) VALUES ($1, $2, '{control.start}')`, m1, member)

	rows := func(n int64, err error) int64 {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return n
	}

	t.Run("a second active record of the guest is refused", func(t *testing.T) {
		err := q.InsertPortalMachine(ctx, gen.InsertPortalMachineParams{
			ID: uuid.New(), ClusterID: c1, Vmid: 201, GuestType: "qemu", GuestFirstSeen: seen,
			OwnerID: pgtype.UUID{Bytes: owner, Valid: true},
		})
		if err == nil {
			t.Fatal("two active records for one guest")
		}
	})

	t.Run("the identity check's effects apply to the record Load read only", func(t *testing.T) {
		wrong := gen.MarkPortalMachineReviewNeededParams{ID: m1, ExpectedPveUid: "u9", ExpectedFirstSeen: seen}
		if n := rows(q.MarkPortalMachineReviewNeeded(ctx, wrong)); n != 0 {
			t.Errorf("review mark on another uid changed %d rows", n)
		}
		read := gen.MarkPortalMachineReviewNeededParams{ID: m1, ExpectedPveUid: "u1", ExpectedFirstSeen: seen}
		if n := rows(q.MarkPortalMachineReviewNeeded(ctx, read)); n != 1 {
			t.Fatalf("review mark changed %d rows, want 1", n)
		}
		// Staff confirm: the record is re-anchored, so a request that read the old record cannot detach it.
		reseen := seen.Add(time.Hour)
		if n := rows(q.ConfirmPortalMachineIdentity(ctx, gen.ConfirmPortalMachineIdentityParams{ID: m1, PveUid: "u2", GuestFirstSeen: reseen})); n != 1 {
			t.Fatalf("confirm changed %d rows, want 1", n)
		}
		stale := gen.DetachPortalMachineParams{ID: m1, ExpectedPveUid: "u1", ExpectedFirstSeen: seen}
		if n := rows(q.DetachPortalMachine(ctx, stale)); n != 0 {
			t.Errorf("a stale detach changed %d rows", n)
		}
		fresh := gen.DetachPortalMachineParams{ID: m1, ExpectedPveUid: "u2", ExpectedFirstSeen: reseen}
		if n := rows(q.DetachPortalMachine(ctx, fresh)); n != 1 {
			t.Errorf("a detach of the current record changed %d rows, want 1", n)
		}
	})

	t.Run("limits, suspension and removal", func(t *testing.T) {
		insert(uuid.New(), c1, 203, "linux03") // m1 is detached now: a new record of its guest is allowed
		active, err := q.GetActivePortalMachineByGuest(ctx, gen.GetActivePortalMachineByGuestParams{ClusterID: c1, Vmid: 203})
		if err != nil {
			t.Fatal(err)
		}
		if n := rows(q.UpdatePortalMachineLimits(ctx, gen.UpdatePortalMachineLimitsParams{ID: active.ID, MemorySnapshots: pgtype.Bool{Bool: true, Valid: true}})); n != 1 {
			t.Fatal("limits not updated")
		}
		if got, _ := q.GetActivePortalMachineByGuest(ctx, gen.GetActivePortalMachineByGuestParams{ClusterID: c1, Vmid: 203}); got.SnapshotLimit != 3 || !got.MemorySnapshots {
			t.Errorf("limit %d memory %v, want the unsent limit kept (3) and memory on", got.SnapshotLimit, got.MemorySnapshots)
		}
		// The invite reads the machine's own people limit (locked), and a limits update that omits it keeps it.
		if n := rows(q.UpdatePortalMachineLimits(ctx, gen.UpdatePortalMachineLimitsParams{ID: active.ID, PeopleLimit: pgtype.Int4{Int32: 1, Valid: true}})); n != 1 {
			t.Fatal("people limit not updated")
		}
		rows(q.UpdatePortalMachineLimits(ctx, gen.UpdatePortalMachineLimitsParams{ID: active.ID, MemorySnapshots: pgtype.Bool{Bool: false, Valid: true}}))
		if inv, err := q.GetPortalMachineForInvite(ctx, active.ID); err != nil || inv.PeopleLimit != 1 {
			t.Errorf("invite read people limit %d (%v), want 1 kept", inv.PeopleLimit, err)
		}
		// What is turned off: kept by an update that omits it (NULL), cleared by an empty list.
		for _, step := range []struct{ send, want []string }{{[]string{"backup.create"}, []string{"backup.create"}}, {nil, []string{"backup.create"}}, {[]string{}, nil}} {
			rows(q.UpdatePortalMachineLimits(ctx, gen.UpdatePortalMachineLimitsParams{ID: active.ID, DeniedPermissions: step.send}))
			if m, err := q.GetPortalMachineBackupState(ctx, active.ID); err != nil || !slices.Equal(m.DeniedPermissions, step.want) {
				t.Errorf("sent %v: %v is off (%v), want %v", step.send, m.DeniedPermissions, err, step.want)
			}
		}
		rows(q.SuspendPortalMachine(ctx, m2))
		first, _ := q.GetActivePortalMachineByGuest(ctx, gen.GetActivePortalMachineByGuestParams{ClusterID: c2, Vmid: 202})
		rows(q.SuspendPortalMachine(ctx, m2))
		again, _ := q.GetActivePortalMachineByGuest(ctx, gen.GetActivePortalMachineByGuestParams{ClusterID: c2, Vmid: 202})
		if !first.SuspendedAt.Valid || !again.SuspendedAt.Time.Equal(first.SuspendedAt.Time) {
			t.Errorf("suspended_at %v then %v: the first time must be kept", first.SuspendedAt, again.SuspendedAt)
		}
		rows(q.ResumePortalMachine(ctx, m2))
		if got, _ := q.GetActivePortalMachineByGuest(ctx, gen.GetActivePortalMachineByGuestParams{ClusterID: c2, Vmid: 202}); got.SuspendedAt.Valid {
			t.Error("still suspended after resume")
		}
		exec(`INSERT INTO portal_machine_users (machine_id, user_id, permissions) VALUES ($1, $2, '{}')`, m2, member)
		people, err := q.ListPortalMachineMembersForStaff(ctx, m2)
		if err != nil || len(people) != 1 || !people[0].Pending {
			t.Errorf("people = %+v (%v), want the one pending member", people, err)
		}
		if n := rows(q.RemovePortalMachineMember(ctx, gen.RemovePortalMachineMemberParams{MachineID: m2, UserID: other})); n != 0 {
			t.Error("removed a person who was not there")
		}
		if n := rows(q.RemoveAllPortalMachineMembers(ctx, m2)); n != 1 {
			t.Errorf("removed %d people, want 1", n)
		}
	})

	t.Run("the list is scoped by cluster and the counts follow the person", func(t *testing.T) {
		ids := func(clusters []uuid.UUID) []uuid.UUID {
			list, err := q.ListPortalAdminMachines(ctx, clusters)
			if err != nil {
				t.Fatal(err)
			}
			var out []uuid.UUID
			for _, r := range list {
				if r.ID == m2 || r.ClusterID == c1 || r.ClusterID == c2 {
					out = append(out, r.ClusterID)
				}
			}
			return out
		}
		if got := ids([]uuid.UUID{c2}); !slices.Equal(got, []uuid.UUID{c2}) {
			t.Errorf("scoped to c2: %v", got)
		}
		if got := ids([]uuid.UUID{}); len(got) != 0 {
			t.Errorf("scoped to no cluster: %v, want nothing", got)
		}
		if got := ids(nil); len(got) != 2 {
			t.Errorf("unscoped: %v, want both clusters' active machines", got)
		}
		count := func(clusters []uuid.UUID, vmClusters ...[]uuid.UUID) map[uuid.UUID]int64 {
			arg := gen.CountPortalMachinesByUserParams{UserIds: []uuid.UUID{owner, member, other}, ClusterIds: clusters}
			if len(vmClusters) > 0 {
				arg.VmClusterIds = vmClusters[0]
			}
			counts, err := q.CountPortalMachinesByUser(ctx, arg)
			if err != nil {
				t.Fatal(err)
			}
			got := map[uuid.UUID]int64{}
			for _, c := range counts {
				got[c.UserID] = c.Machines
			}
			return got
		}
		if got := count(nil); got[owner] != 2 || got[member] != 0 || got[other] != 0 {
			t.Errorf("counts = %v, want the owner's two active machines (the detached one is not counted) and nobody else", got)
		}
		// Only machines in the clusters the caller manages are counted.
		if got := count([]uuid.UUID{c1}); got[owner] != 1 {
			t.Errorf("scoped to c1: %v, want one machine", got)
		}
		if got := count(nil, []uuid.UUID{}); got[owner] != 0 {
			t.Errorf("a caller who may view no VM: %v, want none counted", got)
		}
		if got := count([]uuid.UUID{}); got[owner] != 0 {
			t.Errorf("scoped to no cluster: %v, want none", got)
		}
	})

	t.Run("a destroyed guest's record is detached once", func(t *testing.T) {
		id, err := q.DetachPortalMachineByGuest(ctx, gen.DetachPortalMachineByGuestParams{ClusterID: c2, Vmid: 202})
		if err != nil || id != m2 {
			t.Fatalf("detach by guest = %v, %v, want %v", id, err, m2)
		}
		if _, err := q.DetachPortalMachineByGuest(ctx, gen.DetachPortalMachineByGuestParams{ClusterID: c2, Vmid: 202}); !errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("second detach = %v, want no rows", err)
		}
	})

	t.Run("a finished destroy or restore changes only a record handed over before it", func(t *testing.T) {
		vm := int32(204)
		rec := uuid.New()
		insert(rec, c1, vm, "linux04")
		past, future := time.Now().Add(-time.Hour), time.Now().Add(time.Hour)
		restored := func(finished time.Time) int {
			ids, err := q.MarkPortalMachineRestored(ctx, gen.MarkPortalMachineRestoredParams{ClusterID: c1, Vmid: vm, FinishedAt: finished})
			if err != nil {
				t.Fatal(err)
			}
			return len(ids)
		}
		if _, err := q.DetachPortalMachineOfDestroyedGuest(ctx, gen.DetachPortalMachineOfDestroyedGuestParams{ClusterID: c1, Vmid: vm, StartedAt: past}); !errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("a destroy that began before the handover detached it: %v", err)
		}
		if n := restored(past); n != 0 {
			t.Errorf("a restore that ended before the handover marked it: marked %d", n)
		}
		// Staff's confirmation stamps the record; a restore that ended before it was seen by it.
		if n := rows(q.ConfirmPortalMachineIdentity(ctx, gen.ConfirmPortalMachineIdentityParams{ID: rec, PveUid: "u1", GuestFirstSeen: past})); n != 1 {
			t.Fatalf("confirm changed %d rows, want 1", n)
		}
		confirmed := time.Now().Add(-time.Minute)
		if n := restored(confirmed.Add(-time.Minute)); n != 0 {
			t.Errorf("a restore that ended before the confirmation marked it: marked %d", n)
		}
		if n := restored(future); n != 1 {
			t.Errorf("restore ending after the handover and the confirmation: marked %d", n)
		}
		if n := restored(future); n != 0 {
			t.Errorf("a second restore marked it again: marked %d", n)
		}
		if _, err := q.DetachPortalMachineOfDestroyedGuest(ctx, gen.DetachPortalMachineOfDestroyedGuestParams{ClusterID: c1, Vmid: vm, StartedAt: future}); err != nil {
			t.Errorf("destroy after the handover: %v", err)
		}
	})

	t.Run("a member's first open is stamped once", func(t *testing.T) {
		exec(`INSERT INTO portal_machine_users (machine_id, user_id, permissions) VALUES ($1, $2, '{}')`, m1, other)
		arg := gen.MarkPortalMemberOpenedParams{MachineID: m1, UserID: other}
		if a, b := rows(q.MarkPortalMemberOpened(ctx, arg)), rows(q.MarkPortalMemberOpened(ctx, arg)); a != 1 || b != 0 {
			t.Errorf("stamps = %d then %d, want 1 then 0", a, b)
		}
	})

	// other is on m1 (detached) and, from here, on guest 203's active record.
	t.Run("a member's delete takes it off its active machines itself, and holds back an invite", func(t *testing.T) {
		active, err := q.GetActivePortalMachineByGuest(ctx, gen.GetActivePortalMachineByGuestParams{ClusterID: c1, Vmid: 203})
		if err != nil {
			t.Fatal(err)
		}
		exec(`INSERT INTO portal_machine_users (machine_id, user_id, permissions) VALUES ($1, $2, '{}')`, active.ID, other)
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if _, err := q.WithTx(tx).LockUserForDelete(ctx, other); err != nil {
			t.Fatal(err)
		}
		// An invite's lookup of the account waits for the delete's lock; lock_timeout ends the wait here.
		inv, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		_, err = inv.Exec(ctx, `SET LOCAL lock_timeout = '50ms'`)
		if err == nil {
			_, err = q.WithTx(inv).FindInviteeAccounts(ctx, "portal-staff-c@example.com")
		}
		_ = inv.Rollback(ctx)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "55P03" {
			t.Errorf("an invite of the account during its delete = %v, want it held back by the lock", err)
		}
		left, err := q.WithTx(tx).RemovePortalMembershipsOf(ctx, other)
		if err != nil || len(left) != 1 || left[0].MachineID != active.ID || left[0].ClusterID != c1 || left[0].Vmid != 203 {
			t.Fatalf("removed = %+v (%v), want only the place on the active record", left, err)
		}
		if n, err := q.WithTx(tx).DeleteUser(ctx, other); err != nil || n != 1 {
			t.Fatalf("delete: %d rows, %v", n, err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		var places int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM portal_machine_users WHERE user_id = $1`, other).Scan(&places); err != nil || places != 0 {
			t.Errorf("places left = %d (%v), want the detached machine's gone with the account", places, err)
		}
	})

	// Last: it deletes the owner. Guest 203's record is the owner's one active machine by now.
	t.Run("an owner is deleted only with its machines detached in the same transaction", func(t *testing.T) {
		var pgErr *pgconn.PgError
		if _, err := q.DeleteUser(ctx, owner); !errors.As(err, &pgErr) || pgErr.ConstraintName != "portal_machines_owner_or_detached" {
			t.Fatalf("deleting an owner of an active machine = %v, want the owner check's refusal", err)
		}
		ownerID := pgtype.UUID{Bytes: owner, Valid: true}
		listed, err := q.ListPortalMachinesOwnedBy(ctx, ownerID)
		if err != nil || len(listed) != 1 || listed[0].Vmid != 203 || listed[0].GuestRowType.Valid || listed[0].DisplayName != "linux03" {
			t.Fatalf("listed = %+v (%v), want only guest 203's record, with no guest row", listed, err)
		}
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		detached, err := q.WithTx(tx).DetachPortalMachinesOwnedBy(ctx, ownerID)
		if err != nil || len(detached) != 1 || detached[0].ID != listed[0].ID {
			t.Fatalf("detached = %+v (%v), want the listed record", detached, err)
		}
		if n, err := q.WithTx(tx).DeleteUser(ctx, owner); err != nil || n != 1 {
			t.Fatalf("delete after the detach: %d rows, %v", n, err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		var kept bool
		if err := pool.QueryRow(ctx, `SELECT detached_at IS NOT NULL AND owner_id IS NULL FROM portal_machines WHERE id = $1`,
			listed[0].ID).Scan(&kept); err != nil || !kept {
			t.Errorf("the record is kept, detached and without its owner: %v (%v)", kept, err)
		}
	})
}
