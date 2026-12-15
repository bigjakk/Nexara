package db

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	gen "github.com/bigjakk/nexara/internal/db/generated"
)

// TestPortalAccessQueries: who sees which machine. The owner and a member see an active
// one; a stranger sees nothing, and nobody sees a detached one, in the single lookup,
// the list and the count alike. Skipped without NEXARA_TEST_DB_URL.
func TestPortalAccessQueries(t *testing.T) {
	env := setupMigration(t)
	defer env.Cleanup()
	migrateUp(t, env.Migrate)
	ctx, pool, q := env.Ctx, env.Pool, gen.New(env.Pool)

	owner := uuid.MustParse("17700000-0000-4000-8000-000000000001")
	member := uuid.MustParse("17700000-0000-4000-8000-000000000002")
	stranger := uuid.MustParse("17700000-0000-4000-8000-000000000003")
	clusterID := uuid.MustParse("17700000-0000-4000-8000-0000000000c1")
	active := uuid.MustParse("17700000-0000-4000-8000-0000000000a1")
	detached := uuid.MustParse("17700000-0000-4000-8000-0000000000a2")

	// A defer registered after Cleanup's, with its own context (see migration_075_test.go).
	purge := func() {
		pctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = pool.Exec(pctx, `DELETE FROM clusters WHERE id = $1`, clusterID)
		_, _ = pool.Exec(pctx, `DELETE FROM users WHERE id = ANY($1)`, []uuid.UUID{owner, member, stranger})
	}
	purge()
	defer purge()

	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("seed %q: %v", sql, err)
		}
	}
	for i, id := range []uuid.UUID{owner, member, stranger} {
		exec(`INSERT INTO users (id, email, password_hash) VALUES ($1, $2, '')`, id, "portal-access-"+string(rune('a'+i))+"@example.com")
	}
	exec(`INSERT INTO clusters (id, name, api_url, token_id, token_secret_encrypted)
	      VALUES ($1, 'portal-access-test', 'https://invalid.local', 'tok', 'enc')`, clusterID)
	exec(`INSERT INTO portal_machines (id, cluster_id, vmid, guest_type, guest_first_seen, owner_id)
	      VALUES ($1, $3, 101, 'qemu', now(), $2)`, active, owner, clusterID)
	exec(`INSERT INTO portal_machines (id, cluster_id, vmid, guest_type, guest_first_seen, owner_id, detached_at)
	      VALUES ($1, $3, 102, 'qemu', now(), $2, now())`, detached, owner, clusterID)
	for _, m := range []uuid.UUID{active, detached} {
		exec(`INSERT INTO portal_machine_users (machine_id, user_id, permissions) VALUES ($1, $2, '{control.start}')`, m, member)
	}

	tests := []struct {
		name      string
		user      uuid.UUID
		machine   uuid.UUID
		found     bool
		isOwner   bool
		listed    []uuid.UUID
		wantCount int64
	}{
		{"owner, active", owner, active, true, true, []uuid.UUID{active}, 1},
		{"member, active", member, active, true, false, []uuid.UUID{active}, 1},
		{"stranger, active", stranger, active, false, false, nil, 0},
		{"owner, detached", owner, detached, false, false, []uuid.UUID{active}, 1},
		{"member, detached", member, detached, false, false, []uuid.UUID{active}, 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			row, err := q.GetPortalAccess(ctx, gen.GetPortalAccessParams{UserID: tc.user, MachineID: tc.machine})
			switch {
			case tc.found && err != nil:
				t.Fatalf("GetPortalAccess: %v", err)
			case !tc.found && !errors.Is(err, pgx.ErrNoRows):
				t.Fatalf("GetPortalAccess err = %v, want no rows", err)
			case tc.found && row.IsOwner != tc.isOwner:
				t.Errorf("is_owner = %v, want %v", row.IsOwner, tc.isOwner)
			case tc.found && !tc.isOwner && !slices.Equal(row.MemberPermissions, []string{"control.start"}):
				t.Errorf("member permissions = %v", row.MemberPermissions)
			}

			list, err := q.ListPortalMachinesForUser(ctx, tc.user)
			if err != nil {
				t.Fatalf("ListPortalMachinesForUser: %v", err)
			}
			var ids []uuid.UUID
			for _, r := range list {
				ids = append(ids, r.ID)
			}
			if !slices.Equal(ids, tc.listed) {
				t.Errorf("listed %v, want %v", ids, tc.listed)
			}
			n, err := q.CountPortalMachinesForUser(ctx, tc.user)
			if err != nil || n != tc.wantCount {
				t.Errorf("count = %d (%v), want %d", n, err, tc.wantCount)
			}
		})
	}
}
