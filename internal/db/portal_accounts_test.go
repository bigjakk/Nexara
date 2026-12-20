package db

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	gen "github.com/bigjakk/nexara/internal/db/generated"
)

// TestAccountSetupTokenQueries: a set-password link is spent by one conditional statement
// (of two racing requests one wins; used, expired and unknown links match nothing) and
// works only while its account holds a place on an active machine; the password is a
// compare-and-set on the empty hash; the cleanup deletes only a pending account with no
// live link and no part in a machine. Skipped without NEXARA_TEST_DB_URL.
func TestAccountSetupTokenQueries(t *testing.T) {
	env := setupMigration(t)
	defer env.Cleanup()
	migrateUp(t, env.Migrate)
	ctx, pool, q := env.Ctx, env.Pool, gen.New(env.Pool)

	ids := map[string]uuid.UUID{}
	for _, n := range []string{"live", "expired", "kept", "setpw", "bare", "replaced", "elsewhere", "detached"} {
		ids[n] = uuid.New()
	}
	purge := func() {
		pctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		for _, id := range ids {
			_, _ = pool.Exec(pctx, `DELETE FROM users WHERE id = $1`, id)
		}
	}
	purge()
	defer purge()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("seed %q: %v", sql, err)
		}
	}
	for n, id := range ids {
		exec(`INSERT INTO users (id, email, password_hash) VALUES ($1, $2, '')`, id, "setup-token-"+n+"@example.com")
	}
	clusterID, vmid := uuid.New(), int32(100)
	defer func() { _, _ = pool.Exec(context.Background(), `DELETE FROM clusters WHERE id = $1`, clusterID) }()
	exec(`INSERT INTO clusters (id, name, api_url, token_id, token_secret_encrypted)
	      VALUES ($1, 'setup-token-test', 'https://invalid.local', 'tok', 'enc')`, clusterID)
	machine := func(owner uuid.UUID, detached bool) uuid.UUID {
		id := uuid.New()
		vmid++
		exec(`INSERT INTO portal_machines (id, cluster_id, vmid, guest_type, guest_first_seen, owner_id, detached_at)
		      VALUES ($1, $2, $3, 'qemu', now(), $4, CASE WHEN $5 THEN now() END)`, id, clusterID, vmid, owner, detached)
		return id
	}
	kept := machine(ids["kept"], false)
	machine(ids["setpw"], false) // the owner of a machine; "elsewhere" below is a person on one
	token := func(user uuid.UUID, hash string, expires time.Time, used bool) {
		exec(`INSERT INTO account_setup_tokens (user_id, token_hash, purpose, expires_at, used_at)
		      VALUES ($1, $2, 'invite', $3, CASE WHEN $4 THEN now() END)`, user, hash, expires, used)
	}
	soon, past := time.Now().Add(time.Hour), time.Now().Add(-time.Hour)
	token(ids["live"], "hash-live", soon, false)
	token(ids["live"], "hash-used", soon, true)
	token(ids["expired"], "hash-expired", past, false)
	token(ids["setpw"], "hash-setpw", soon, false)

	// Two requests presenting one link: exactly one is given the account.
	var wg sync.WaitGroup
	wins := make(chan uuid.UUID, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if id, err := q.SpendAccountSetupToken(ctx, "hash-live"); err == nil {
				wins <- id
			} else if !errors.Is(err, pgx.ErrNoRows) {
				t.Errorf("spend: %v", err)
			}
		}()
	}
	wg.Wait()
	close(wins)
	if got := len(wins); got != 1 {
		t.Errorf("%d requests spent the same link, want exactly 1", got)
	}
	for _, h := range []string{"hash-live", "hash-used", "hash-expired", "hash-unknown"} {
		if _, err := q.SpendAccountSetupToken(ctx, h); !errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("spend %s after the race: err = %v, want no rows", h, err)
		}
	}

	// check reads without spending, and answers nothing for a spent or expired link.
	if email, err := q.CheckAccountSetupToken(ctx, "hash-setpw"); err != nil || email != "setup-token-setpw@example.com" {
		t.Errorf("check = %q, %v", email, err)
	}
	if _, err := q.CheckAccountSetupToken(ctx, "hash-setpw"); err != nil {
		t.Errorf("a second check spent the link: %v", err)
	}
	if _, err := q.CheckAccountSetupToken(ctx, "hash-expired"); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("check of an expired link: %v", err)
	}

	// The password is set once: the second set finds a hash and changes nothing.
	for i, want := range []int64{1, 0} {
		n, err := q.SetInvitedAccountPassword(ctx, gen.SetInvitedAccountPasswordParams{ID: ids["setpw"], PasswordHash: "hash-" + string(rune('a'+i))})
		if err != nil || n != want {
			t.Errorf("set password #%d: %d rows, %v; want %d", i+1, n, err, want)
		}
	}

	// An owner change (the statement itself), a removal or a detach that took an account's
	// last place ends its link in both statements; a place left on another machine keeps it.
	for _, n := range []string{"replaced", "elsewhere"} {
		if _, err := q.SetPortalMachineOwner(ctx, gen.SetPortalMachineOwnerParams{
			ID: machine(ids[n], false), OwnerID: pgtype.UUID{Bytes: ids["kept"], Valid: true}}); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO portal_machine_users (machine_id, user_id) VALUES ($1, $2)`, kept, ids["elsewhere"])
	machine(ids["detached"], true)
	exec(`INSERT INTO portal_machine_users (machine_id, user_id) VALUES ($1, $2)`, machine(ids["kept"], true), ids["detached"])
	for _, tc := range []struct {
		name  string
		works bool
	}{{"replaced", false}, {"elsewhere", true}, {"detached", false}} {
		token(ids[tc.name], "hash-"+tc.name, soon, false)
		_, checkErr := q.CheckAccountSetupToken(ctx, "hash-"+tc.name)
		set, err := q.SetInvitedAccountPassword(ctx, gen.SetInvitedAccountPasswordParams{ID: ids[tc.name], PasswordHash: "hash-x"})
		if err != nil || (checkErr == nil) != tc.works || (set == 1) != tc.works {
			t.Errorf("%s: check %v, password set on %d rows (%v); want the link to work: %t", tc.name, checkErr, set, err, tc.works)
		}
	}

	// Cleanup: "expired" has no live link and no access, so it goes; "live" (its link was
	// spent but the account is not set up) goes too; "kept" holds a machine; "setpw" has a password.
	ids2, err := q.ListStalePendingAccountCandidates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	deleted, err := q.DeleteStalePendingAccounts(ctx, ids2)
	if err != nil {
		t.Fatal(err)
	}
	got := map[uuid.UUID]bool{}
	for _, id := range deleted {
		got[id] = true
	}
	if !got[ids["expired"]] || !got[ids["live"]] || got[ids["kept"]] || got[ids["setpw"]] || got[ids["bare"]] {
		t.Errorf("cleanup deleted %v; want expired and live gone, kept, setpw and bare (never invited) left", got)
	}
}

// AdoptPendingLocalAccount changes only the one account an address names while it is an
// invite's pending local account, matched in any ASCII case: never one with a password, a
// deactivated one, the legacy admin, one given a role, another source's, or a case twin.
// Skipped without NEXARA_TEST_DB_URL.
func TestAdoptPendingLocalAccount(t *testing.T) {
	env := setupMigration(t)
	defer env.Cleanup()
	migrateUp(t, env.Migrate)
	ctx, pool, q := env.Ctx, env.Pool, gen.New(env.Pool)

	seeds := map[string][]any{ // email, password_hash, role, auth_source, is_active
		"pending":  {"adopt-pending@example.com", "", "user", "local", true},
		"password": {"adopt-password@example.com", "set", "user", "local", true},
		"inactive": {"adopt-inactive@example.com", "", "user", "local", false},
		"admin":    {"adopt-admin@example.com", "", "admin", "local", true},
		"ldap":     {"adopt-ldap@example.com", "", "user", "ldap", true},
		"twin":     {"adopt-twin@example.com", "", "user", "local", true},
		"Twin":     {"ADOPT-TWIN@example.com", "", "user", "local", true},
		"role":     {"adopt-role@example.com", "", "user", "local", true},
		"kelvin":   {"adopt-kelvin@example.com", "", "user", "local", true},
		"noid":     {"adopt-noid@example.com", "", "user", "local", true},
	}
	ids := map[string]uuid.UUID{}
	for n := range seeds {
		ids[n] = uuid.New()
	}
	purge := func() {
		pctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		for _, id := range ids {
			_, _ = pool.Exec(pctx, `DELETE FROM users WHERE id = $1`, id)
		}
	}
	purge()
	defer purge()
	for n, s := range seeds {
		if _, err := pool.Exec(ctx, `INSERT INTO users (id, email, password_hash, role, auth_source, is_active)
		    VALUES ($1, $2, $3, $4, $5, $6)`, append([]any{ids[n]}, s...)...); err != nil {
			t.Fatalf("seed %s: %v", n, err)
		}
	}
	if _, err := pool.Exec(ctx, `INSERT INTO user_roles (user_id, role_id) SELECT $1, id FROM roles LIMIT 1`, ids["role"]); err != nil {
		t.Fatalf("seed the role: %v", err)
	}
	for _, tc := range []struct{ email, adopted string }{
		{"ADOPT-PENDING@Example.com", "pending"},
		{"adopt-password@example.com", ""},
		{"adopt-inactive@example.com", ""},
		{"adopt-admin@example.com", ""},
		{"adopt-ldap@example.com", ""},
		{"adopt-twin@example.com", ""},
		{"adopt-role@example.com", ""},
		{"adopt-\u212Aelvin@example.com", ""}, // the Kelvin sign: case is ignored between ASCII addresses only
	} {
		u, err := q.AdoptPendingLocalAccount(ctx, gen.AdoptPendingLocalAccountParams{AuthSource: "oidc",
			OidcIssuer: "https://idp.example.com", OidcSubject: "subject01", Email: tc.email})
		if tc.adopted == "" && !errors.Is(err, pgx.ErrNoRows) || tc.adopted != "" && (err != nil || u.ID != ids[tc.adopted] ||
			u.AuthSource != "oidc" || u.OidcIssuer != "https://idp.example.com" || u.OidcSubject != "subject01") {
			t.Errorf("adopting %s: %v (%v %s), want %q adopted", tc.email, err, u.ID, u.AuthSource, tc.adopted)
		}
	}
	// An SSO adoption without an identity would leave an unbound SSO account: refused.
	if _, err := q.AdoptPendingLocalAccount(ctx, gen.AdoptPendingLocalAccountParams{AuthSource: "oidc",
		Email: "adopt-noid@example.com"}); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("an SSO adoption with no identity: %v, want no row", err)
	}
}

// TestPasswordResetQueries: the statements that state the customer-account rule agree on one
// matrix of accounts, a moved epoch included; a reset link is spent once, and only as a reset
// link (an invite's link is none, nor the reverse); a new link supersedes the reset links alone.
// Skipped without NEXARA_TEST_DB_URL.
func TestPasswordResetQueries(t *testing.T) {
	env := setupMigration(t)
	defer env.Cleanup()
	migrateUp(t, env.Migrate)
	ctx, pool, q := env.Ctx, env.Pool, gen.New(env.Pool)

	type seed struct {
		hash, role, source string
		active             bool
		place              string // owner, member, detached or none
		customer           bool   // GetPasswordResetAccount's flag: the rule but for the password
		epoch              int64  // the account's; every link below is issued at 0
	}
	seeds := map[string]seed{
		"owner":    {"set", "user", "local", true, "owner", true, 0},
		"member":   {"set", "user", "local", true, "member", true, 0},
		"pending":  {"", "user", "local", true, "owner", true, 0},
		"moved":    {"set", "user", "local", true, "owner", true, 1},
		"role":     {"set", "user", "local", true, "owner", false, 0},
		"admin":    {"set", "admin", "local", true, "owner", false, 0},
		"ldap":     {"set", "user", "ldap", true, "owner", false, 0},
		"oidc":     {"set", "user", "oidc", true, "owner", false, 0},
		"inactive": {"set", "user", "local", false, "owner", false, 0},
		"detached": {"set", "user", "local", true, "detached", false, 0},
		"none":     {"set", "user", "local", true, "none", false, 0},
	}
	ids := map[string]uuid.UUID{"host": uuid.New()}
	for n := range seeds {
		ids[n] = uuid.New()
	}
	clusterID := uuid.New()
	purge := func() {
		pctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = pool.Exec(pctx, `DELETE FROM clusters WHERE id = $1`, clusterID)
		for _, id := range ids {
			// The audit rows first: the user's delete would leave them with no user, which a
			// migration chain going down past 000051 refuses.
			_, _ = pool.Exec(pctx, `DELETE FROM audit_log WHERE user_id = $1`, id)
			_, _ = pool.Exec(pctx, `DELETE FROM users WHERE id = $1`, id)
		}
	}
	purge()
	defer purge()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("seed %q: %v", sql, err)
		}
	}
	exec(`INSERT INTO users (id, email, password_hash) VALUES ($1, 'reset-host@example.com', 'set')`, ids["host"])
	exec(`INSERT INTO clusters (id, name, api_url, token_id, token_secret_encrypted)
	      VALUES ($1, 'reset-token-test', 'https://invalid.local', 'tok', 'enc')`, clusterID)
	vmid := int32(200)
	machine := func(owner uuid.UUID, detached bool) uuid.UUID {
		id := uuid.New()
		vmid++
		exec(`INSERT INTO portal_machines (id, cluster_id, vmid, guest_type, guest_first_seen, owner_id, detached_at)
		      VALUES ($1, $2, $3, 'qemu', now(), $4, CASE WHEN $5 THEN now() END)`, id, clusterID, vmid, owner, detached)
		return id
	}
	hosted := machine(ids["host"], false)
	soon := time.Now().Add(time.Hour)
	link := func(user uuid.UUID, hash, purpose string, expires time.Time) {
		exec(`INSERT INTO account_setup_tokens (user_id, token_hash, purpose, expires_at) VALUES ($1, $2, $3, $4)`,
			user, hash, purpose, expires)
	}
	for n, s := range seeds {
		exec(`INSERT INTO users (id, email, password_hash, role, auth_source, is_active, auth_epoch) VALUES ($1, $2, $3, $4, $5, $6, $7)`,
			ids[n], "reset-"+n+"@example.com", s.hash, s.role, s.source, s.active, s.epoch)
		switch s.place {
		case "owner":
			machine(ids[n], false)
		case "member":
			exec(`INSERT INTO portal_machine_users (machine_id, user_id) VALUES ($1, $2)`, hosted, ids[n])
		case "detached":
			machine(ids[n], true)
			exec(`INSERT INTO portal_machine_users (machine_id, user_id) VALUES ($1, $2)`, machine(ids["host"], true), ids[n])
		}
		link(ids[n], "reset-"+n, "reset", soon)
	}
	exec(`INSERT INTO user_roles (user_id, role_id) SELECT $1, id FROM roles LIMIT 1`, ids["role"])

	for n, s := range seeds {
		resettable := s.customer && s.hash != "" && s.epoch == 0
		acct, err := q.GetPasswordResetAccount(ctx, ids[n])
		if err != nil || acct.Customer != s.customer || acct.Pending != (s.hash == "") || acct.AuthEpoch != s.epoch {
			t.Errorf("%s: account = %+v, %v; want customer %t", n, acct, err, s.customer)
		}
		_, checkErr := q.CheckPasswordResetToken(ctx, "reset-"+n)
		set, err := q.SetPasswordFromResetLink(ctx, gen.SetPasswordFromResetLinkParams{ID: ids[n], PasswordHash: "new"})
		if err != nil || (checkErr == nil) != resettable || (set == 1) != resettable {
			t.Errorf("%s: check %v, password set on %d rows (%v); want the link to work: %t", n, checkErr, set, err, resettable)
		}
	}

	// Two requests presenting one link: exactly one spends it.
	var wg sync.WaitGroup
	wins := make(chan uuid.UUID, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if row, err := q.SpendPasswordResetToken(ctx, "reset-member"); err == nil {
				wins <- row.UserID
			} else if !errors.Is(err, pgx.ErrNoRows) {
				t.Errorf("spend: %v", err)
			}
		}()
	}
	wg.Wait()
	close(wins)
	if got := len(wins); got != 1 {
		t.Errorf("%d requests spent the same reset link, want exactly 1", got)
	}

	// A link is only ever what its purpose says, and an expired one is nothing.
	link(ids["owner"], "invite-owner", "invite", soon)
	link(ids["owner"], "reset-expired", "reset", time.Now().Add(-time.Minute))
	for _, h := range []string{"invite-owner", "reset-expired"} {
		if _, err := q.CheckPasswordResetToken(ctx, h); !errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("reset check of %s: %v, want no row", h, err)
		}
		if _, err := q.SpendPasswordResetToken(ctx, h); !errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("reset spend of %s: %v, want no row", h, err)
		}
	}
	if _, err := q.SpendAccountSetupToken(ctx, "reset-owner"); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("a reset link spent as a set-password link: %v", err)
	}

	// The cap counts the account's reset links of the hour, spent ones included, and no invite.
	exec(`INSERT INTO account_setup_tokens (user_id, token_hash, purpose, expires_at, created_by) VALUES ($1, 'reset-by-staff', 'reset', $2, $3)`,
		ids["owner"], soon, ids["host"])
	for byStaff, want := range map[bool]int64{false: 2, true: 1} {
		if n, err := q.CountPasswordResetLinksSince(ctx, gen.CountPasswordResetLinksSinceParams{UserID: ids["owner"], ByStaff: byStaff}); err != nil || n != want {
			t.Errorf("owner's reset links this hour by staff %t = %d (%v), want %d", byStaff, n, err, want)
		}
	}
	exec(`INSERT INTO audit_log (user_id, resource_type, resource_id, action) VALUES ($1, 'auth', $2, 'password_reset_requested'), ($1, 'auth', $2, 'password_reset')`,
		ids["owner"], ids["owner"].String())
	exec(`INSERT INTO audit_log (user_id, resource_type, resource_id, action, created_at)
	      VALUES ($1, 'auth', $2, 'password_reset_requested', now() - interval '2 hours')`, ids["owner"], ids["owner"].String())
	if n, err := q.CountPasswordResetRequests(ctx, ids["owner"]); err != nil || n.LastHour != 1 || n.LastDay != 2 {
		t.Errorf("owner's reset requests = %+v (%v), want 1 this hour and 2 today", n, err)
	}
	if rows, err := q.FindPasswordResetAccounts(ctx, "RESET-OWNER@example.com"); err != nil || len(rows) != 1 || rows[0].ID != ids["owner"] {
		t.Errorf("accounts for the address in capitals = %+v (%v), want the owner", rows, err)
	}

	// A new link replaces the account's reset links, not its invite link.
	link(ids["owner"], "reset-owner-2", "reset", soon)
	if err := q.SupersedePasswordResetTokens(ctx, ids["owner"]); err != nil {
		t.Fatal(err)
	}
	for h, want := range map[string]bool{"reset-owner": true, "reset-owner-2": true, "invite-owner": false} {
		var used bool
		if err := pool.QueryRow(ctx, `SELECT used_at IS NOT NULL FROM account_setup_tokens WHERE token_hash = $1`, h).Scan(&used); err != nil || used != want {
			t.Errorf("%s used after the supersede = %v (%v), want %v", h, used, err, want)
		}
	}
}
