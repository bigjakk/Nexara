package db

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	gen "github.com/bigjakk/nexara/internal/db/generated"
)

// The SQL-only rules of the portal's Activity and reset count: the tenure bound and the inclusive
// cutoff, which audit rows count (guest rows by VMID, people rows by machine, Proxmox's
// own only for the power actions, silent previews never), the actor columns, the status-change
// filter, the composite cursor, the per-machine reset count and the owner change's tenure.
// Skipped without NEXARA_TEST_DB_URL.
func TestPortalActivityQueries(t *testing.T) {
	env := setupMigration(t)
	defer env.Cleanup()
	migrateUp(t, env.Migrate)
	ctx, pool, q := env.Ctx, env.Pool, gen.New(env.Pool)

	u1 := uuid.MustParse("17800000-0000-4000-8000-000000000001")
	u2 := uuid.MustParse("17800000-0000-4000-8000-000000000002")
	cl := uuid.MustParse("17800000-0000-4000-8000-0000000000c1")
	mach := uuid.MustParse("17800000-0000-4000-8000-0000000000a1")
	other := uuid.MustParse("17800000-0000-4000-8000-0000000000a2")
	id := func(n string) uuid.UUID { return uuid.MustParse("17800000-0000-4000-8000-0000000003" + n) }
	purge := func() {
		pctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = pool.Exec(pctx, `DELETE FROM audit_log WHERE cluster_id = $1`, cl) // before the users: their rows would keep a NULL user_id
		_, _ = pool.Exec(pctx, `DELETE FROM clusters WHERE id = $1`, cl)
		_, _ = pool.Exec(pctx, `DELETE FROM removed_clusters WHERE id = $1`, cl)
		_, _ = pool.Exec(pctx, `DELETE FROM users WHERE id = ANY($1)`, []uuid.UUID{u1, u2})
	}
	purge()
	defer purge()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("seed %q: %v", sql, err)
		}
	}
	exec(`INSERT INTO users (id, email, password_hash) VALUES ($1, 'portal-act-a@example.com', ''), ($2, 'portal-act-b@example.com', '')`, u1, u2)
	exec(`INSERT INTO clusters (id, name, api_url, token_id, token_secret_encrypted)
		VALUES ($1, 'cluster01', 'https://192.0.2.10:8006', 'user@pam!test', 'x')`, cl)
	seen := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for mid, vmid := range map[uuid.UUID]int32{mach: 301, other: 302} {
		if err := q.InsertPortalMachine(ctx, gen.InsertPortalMachineParams{
			ID: mid, ClusterID: cl, Vmid: vmid, GuestType: "qemu", GuestFirstSeen: seen,
			OwnerID: pgtype.UUID{Bytes: u1, Valid: true}, SnapshotLimit: 3,
		}); err != nil {
			t.Fatal(err)
		}
	}

	T := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	at := func(s int) time.Time { return T.Add(time.Duration(s) * time.Second) }
	audit := func(n, source string, user *uuid.UUID, rtype, rid, action, details string, vmid *int32, s int) {
		t.Helper()
		var u any
		if user != nil {
			u = *user
		}
		exec(`INSERT INTO audit_log (id, cluster_id, user_id, resource_type, resource_id, action, details, source, created_at, vmid)
			VALUES ($1, $2, $3, $4, $5, $6, $7::jsonb, $8, $9, $10)`, id(n), cl, u, rtype, rid, action, details, source, at(s), vmid)
	}
	v301, v302 := int32(301), int32(302)
	audit("01", "nexara", &u1, "vm", "x", "start", `{"via":"portal"}`, &v301, 1)
	audit("02", "proxmox", &u1, "vm", "x", "start", `{}`, &v301, 2)
	audit("03", "proxmox", &u1, "vm", "x", "snapshot_create", `{}`, &v301, 3)
	audit("04", "nexara", &u1, "auth", "x", "console_token_mint", `{"silent":true}`, &v301, 4)
	audit("05", "nexara", &u2, "vm", "x", "stop", `{}`, &v301, 5)
	audit("06", "nexara", &u1, "vm", "x", "migrate", `{}`, &v301, 6)
	audit("07", "nexara", &u1, "vm", "x", "start", `{"via":"portal"}`, &v302, 6)
	audit("08", "nexara", &u1, "vm", "x", "start", `{"via":"portal"}`, &v301, 0)
	audit("09", "nexara", &u1, "vm", "x", "reboot", `{"via":"portal"}`, &v301, 5)
	audit("10", "nexara", &u1, "portal_machine", mach.String(), "portal_member_add", `{"via":"portal","target_user_id":"`+u2.String()+`"}`, nil, 7)
	audit("11", "nexara", &u1, "portal_machine", mach.String(), "portal_member_add", `{"via":"portal"}`, &v301, 7)
	audit("12", "nexara", &u1, "portal_machine", other.String(), "portal_member_add", `{"via":"portal"}`, nil, 7)
	audit("13", "nexara", &u2, "task", "x", "stop", `{}`, &v301, 5)       // staff stopped a task, not the machine
	for n, s := range map[string]int{"21": -7200, "22": -60, "23": -30} { // attempts: one outside the hour
		audit(n, "nexara", &u1, "portal_machine", mach.String(), "portal_password_reset_attempt", `{"via":"portal"}`, &v301, s)
	}
	audit("24", "nexara", &u1, "portal_machine", mach.String(), "portal_password_reset", `{"via":"portal"}`, &v301, -20)
	audit("25", "nexara", &u1, "portal_machine", other.String(), "portal_password_reset_attempt", `{"via":"portal"}`, &v302, -10)
	for n, st := range map[string]struct {
		to string
		ex any
		s  int
	}{"31": {"stopped", false, 8}, "32": {"running", true, 9}, "33": {"running", nil, 10}, "34": {"migrating", false, 11}} {
		exec(`INSERT INTO guest_status_changes (id, cluster_id, vmid, guest_type, from_status, to_status, last_seen_at, observed_at, explained)
			VALUES ($1, $2, 301, 'qemu', 'x', $3, $4, $4, $5)`, id(n), cl, st.to, at(st.s), st.ex)
	}

	feed := func(after time.Time, inclusive bool, before time.Time, beforeID string) []gen.ListPortalActivityRow {
		t.Helper()
		arg := gen.ListPortalActivityParams{
			MachineID: mach, ClusterID: pgtype.UUID{Bytes: cl, Valid: true}, Vmid: pgtype.Int4{Int32: 301, Valid: true},
			Actions:        []string{"start", "stop", "reboot", "snapshot_create", "console_token_mint"},
			NativeActions:  []string{"start", "stop", "reboot"},
			MachineActions: []string{"portal_member_add"},
			After:          after, Inclusive: inclusive, MachineAfter: after, MachineInclusive: inclusive, RowLimit: 50, Limit: 50,
		}
		if !before.IsZero() {
			arg.Before = pgtype.Timestamptz{Time: before, Valid: true}
		}
		if beforeID != "" {
			arg.BeforeID = pgtype.Text{String: beforeID, Valid: true}
		}
		rows, err := q.ListPortalActivity(ctx, arg)
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	ids := func(rows []gen.ListPortalActivityRow) []string {
		out := make([]string, len(rows))
		for i, r := range rows {
			out[i] = r.ID[len(r.ID)-2:]
		}
		return out
	}
	check := func(name string, got []gen.ListPortalActivityRow, want ...string) {
		t.Helper()
		if g := ids(got); !slices.Equal(g, want) {
			t.Errorf("%s = %v, want %v", name, g, want)
		}
	}

	all := feed(at(0), false, time.Time{}, "")
	// 31 is the one unexplained, known state; 10 and 11 the machine's people rows, as filed before
	// they carried the VMID and since; 12 is another machine's; 02 is Proxmox's own start; 03, 04, 06, 07, 13 are out.
	check("after the tenure", all, "31", "11", "10", "09", "05", "02", "01")
	check("a cutoff included", feed(at(0), true, time.Time{}, ""), "31", "11", "10", "09", "05", "02", "01", "08")
	check("a later tenure", feed(at(2), false, time.Time{}, ""), "31", "11", "10", "09", "05")
	check("a cursor at a shared time", feed(at(0), false, at(5), id("09").String()), "05", "02", "01")
	check("a bare time cursor", feed(at(0), false, at(5), ""), "02", "01")

	byID := map[string]gen.ListPortalActivityRow{}
	for _, r := range all {
		byID[r.ID[len(r.ID)-2:]] = r
	}
	if r := byID["01"]; !r.ViaPortal || r.Native || r.ActorEmail != "portal-act-a@example.com" {
		t.Errorf("a portal row = %+v, want via portal, not native, with the address", r)
	}
	if r := byID["02"]; !r.Native || r.ViaPortal {
		t.Errorf("Proxmox's own row = %+v, want native", r)
	}
	if r := byID["05"]; r.ViaPortal || r.Native || !r.UserID.Valid {
		t.Errorf("an admin-side row = %+v, want an account, neither via portal nor native", r)
	}
	if r := byID["10"]; r.TargetEmail != "portal-act-b@example.com" || !r.ViaPortal {
		t.Errorf("a people row = %+v, want the target's address", r)
	}
	if r := byID["31"]; r.Kind != "status" || r.Action != "stopped" || r.UserID.Valid {
		t.Errorf("a status row = %+v", r)
	}

	// A restore's row carries the machine's portal restore its details name; another machine's record never joins.
	rid1, rid2 := id("50"), id("51")
	audit("40", "nexara", &u1, "vm", "x", "backup_restored", `{"via":"portal","restore_id":"`+rid1.String()+`"}`, &v301, 12)
	audit("41", "nexara", &u2, "vm", "x", "backup_restored", `{"restore_id":"`+rid2.String()+`"}`, &v301, 13)
	exec(`INSERT INTO portal_restores (id, machine_id, backup_id, backup_time, volid, node, state, outcome)
		VALUES ($1, $3, gen_random_uuid(), $5, 'x', 'pve-01', 'failed', 'finalize_failed'),
		       ($2, $4, gen_random_uuid(), $5, 'x', 'pve-01', 'done', 'restored')`, rid1, rid2, mach, other, at(0))
	restores, err := q.ListPortalActivity(ctx, gen.ListPortalActivityParams{
		MachineID: mach, ClusterID: pgtype.UUID{Bytes: cl, Valid: true}, Vmid: pgtype.Int4{Int32: 301, Valid: true},
		Actions: []string{"backup_restored"}, NativeActions: []string{}, MachineActions: []string{}, After: at(0), MachineAfter: at(0), RowLimit: 50, Limit: 50,
	})
	got := map[string]string{}
	for _, r := range restores {
		got[r.ID[len(r.ID)-2:]] = r.RestoreState + "/" + r.RestoreOutcome
	}
	if err != nil || got["40"] != "failed/finalize_failed" || got["41"] != "/" {
		t.Errorf("restore rows = %v, %v; want 40 failed/finalize_failed and 41 unjoined (another machine's record)", got, err)
	}

	n, err := q.CountPortalPasswordResets(ctx, gen.CountPortalPasswordResetsParams{MachineID: mach, Since: at(-3600)})
	if err != nil || n != 2 {
		t.Errorf("attempts in the hour = %d, %v, want 2: the old one, the results and the other machine's do not count", n, err)
	}

	before, err := q.GetActivePortalMachineByGuest(ctx, gen.GetActivePortalMachineByGuestParams{ClusterID: cl, Vmid: 301})
	if err != nil {
		t.Fatal(err)
	}
	owner := func(u uuid.UUID) time.Time {
		t.Helper()
		if _, err := q.SetPortalMachineOwner(ctx, gen.SetPortalMachineOwnerParams{ID: mach, OwnerID: pgtype.UUID{Bytes: u, Valid: true}}); err != nil {
			t.Fatal(err)
		}
		m, err := q.GetActivePortalMachineByGuest(ctx, gen.GetActivePortalMachineByGuestParams{ClusterID: cl, Vmid: 301})
		if err != nil {
			t.Fatal(err)
		}
		return m.TenureStartedAt
	}
	if same := owner(u1); !same.Equal(before.TenureStartedAt) {
		t.Errorf("the same owner moved the tenure: %v -> %v", before.TenureStartedAt, same)
	}
	if changed := owner(u2); !changed.After(before.TenureStartedAt) {
		t.Errorf("a new owner left the tenure at %v (was %v)", changed, before.TenureStartedAt)
	}
}

// A reservation (lock, count, attempt row, commit) is one transaction on one connection: three
// concurrent ones on a pool of two all finish, which they could not if each held a connection
// under the lock while asking for a second. Mirrors the shape of the handlers' reservePortalReset
// on the real queries. Skipped without NEXARA_TEST_DB_URL.
func TestPortalPasswordReservationsNeedOneConnection(t *testing.T) {
	env := setupMigration(t)
	defer env.Cleanup()
	migrateUp(t, env.Migrate)
	ctx, pool := env.Ctx, env.Pool

	user := uuid.MustParse("17800000-0000-4000-8000-000000000051")
	cl := uuid.MustParse("17800000-0000-4000-8000-0000000000c5")
	mach := uuid.MustParse("17800000-0000-4000-8000-0000000000a5")
	purge := func() {
		pctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = pool.Exec(pctx, `DELETE FROM audit_log WHERE cluster_id = $1`, cl) // before the users: their rows would keep a NULL user_id
		_, _ = pool.Exec(pctx, `DELETE FROM clusters WHERE id = $1`, cl)
		_, _ = pool.Exec(pctx, `DELETE FROM removed_clusters WHERE id = $1`, cl)
		_, _ = pool.Exec(pctx, `DELETE FROM users WHERE id = $1`, user)
	}
	purge()
	defer purge()
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, email, password_hash) VALUES ($1, 'portal-reserve@example.com', '')`, user); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO clusters (id, name, api_url, token_id, token_secret_encrypted)
		VALUES ($1, 'cluster01', 'https://192.0.2.10:8006', 'user@pam!test', 'x')`, cl); err != nil {
		t.Fatal(err)
	}

	cfg := pool.Config().Copy()
	cfg.MaxConns = 2
	small, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer small.Close()

	rctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	errs := make(chan error, 3)
	for range 3 {
		go func() {
			tx, err := small.Begin(rctx)
			if err != nil {
				errs <- err
				return
			}
			defer func() { _ = tx.Rollback(context.WithoutCancel(rctx)) }()
			q := gen.New(small).WithTx(tx)
			if err = q.LockPortalPasswordResets(rctx, mach); err == nil {
				_, err = q.CountPortalPasswordResets(rctx, gen.CountPortalPasswordResetsParams{MachineID: mach, Since: time.Now().Add(-time.Hour)})
			}
			if err == nil {
				err = q.InsertAuditLog(rctx, gen.InsertAuditLogParams{
					ClusterID: pgtype.UUID{Bytes: cl, Valid: true}, UserID: pgtype.UUID{Bytes: user, Valid: true},
					ResourceType: "portal_machine", ResourceID: mach.String(), Action: "portal_password_reset_attempt", Details: []byte(`{}`),
				})
			}
			if err == nil {
				err = tx.Commit(rctx)
			}
			errs <- err
		}()
	}
	for range 3 {
		if err := <-errs; err != nil {
			t.Fatalf("a reservation did not finish on a pool of two: %v", err)
		}
	}
	n, err := gen.New(pool).CountPortalPasswordResets(ctx, gen.CountPortalPasswordResetsParams{MachineID: mach, Since: time.Now().Add(-time.Hour)})
	if err != nil || n != 3 {
		t.Errorf("attempts filed = %d, %v, want 3", n, err)
	}
}
