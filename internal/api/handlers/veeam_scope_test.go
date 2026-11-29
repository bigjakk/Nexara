package handlers

import (
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
)

// Unattributable rows must be visible to global holders only. Getting this
// backwards in the permissive direction shows one tenant's backup inventory to
// another; getting it backwards in the strict direction hides everything from
// everyone until an operator maps a cluster, which is the safe failure.
func TestVeeamScope(t *testing.T) {
	t.Parallel()
	clusterA, clusterB := uuid.New(), uuid.New()
	refA, refB, unmapped := uuid.New(), uuid.New(), uuid.New()
	clusterOf := map[uuid.UUID]uuid.UUID{refA: clusterA, refB: clusterB}
	global := clusterAccess{HasGlobal: true}
	onA := clusterAccess{Allowed: map[uuid.UUID]bool{clusterA: true}}
	onBoth := clusterAccess{Allowed: map[uuid.UUID]bool{clusterA: true, clusterB: true}}

	tests := []struct {
		name   string
		access clusterAccess
		refs   []uuid.UUID
		// object: a backup object placed on refs[0] (or on none)
		object, any, all bool
	}{
		{"global, mapped", global, []uuid.UUID{refA}, true, true, true},
		{"global, never placed", global, nil, true, true, true},
		{"scoped, own cluster", onA, []uuid.UUID{refA}, true, true, true},
		{"scoped, another cluster", onA, []uuid.UUID{refB}, false, false, false},
		{"scoped, unmapped", onA, []uuid.UUID{unmapped}, false, false, false},
		{"scoped, never placed", onA, nil, false, false, false},
		{"scoped on one of a shared job's two clusters", onA, []uuid.UUID{refA, refB}, true, true, false},
		{"scoped on both of them", onBoth, []uuid.UUID{refA, refB}, true, true, true},
		{"a job also reaching an unmapped cluster", onBoth, []uuid.UUID{refA, unmapped}, true, true, false},
		{"no access at all", clusterAccess{}, []uuid.UUID{refA}, false, false, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			scope := veeamScope{access: tc.access, clusterOf: clusterOf}
			first := pgtype.UUID{}
			if len(tc.refs) > 0 {
				first = pgtype.UUID{Bytes: tc.refs[0], Valid: true}
			}
			if got := scope.permitsVeeamCluster(first); got != tc.object {
				t.Errorf("permitsVeeamCluster = %v, want %v", got, tc.object)
			}
			if got := scope.permitsAnyOf(tc.refs); got != tc.any {
				t.Errorf("permitsAnyOf = %v, want %v", got, tc.any)
			}
			if got := scope.permitsAllOf(tc.refs, false); got != tc.all {
				t.Errorf("permitsAllOf = %v, want %v", got, tc.all)
			}
		})
	}

	// An unplaced guest in the job's last run could be any cluster's.
	if (veeamScope{access: onBoth, clusterOf: clusterOf}).permitsAllOf([]uuid.UUID{refA, refB}, true) {
		t.Error("permitsAllOf held for a job with an unplaced guest")
	}
	// nil lifts the SQL filter; a scoped caller must get a non-nil slice.
	if refs := (veeamScope{access: global, clusterOf: clusterOf}).scopedRefs(); refs != nil {
		t.Errorf("global scopedRefs = %v, want nil", refs)
	}
	if refs := (veeamScope{access: clusterAccess{Allowed: map[uuid.UUID]bool{uuid.New(): true}}, clusterOf: clusterOf}).scopedRefs(); refs == nil || len(refs) != 0 {
		t.Errorf("scopedRefs with no visible Veeam cluster = %#v, want a non-nil empty slice", refs)
	}
}

func TestParseVeeamRange(t *testing.T) {
	hours := func(d string) float64 {
		return parseVeeamRange(d).Hours()
	}
	if hours("24h") != 24 {
		t.Errorf("24h = %v", hours("24h"))
	}
	if hours("30d") != 720 {
		t.Errorf("30d = %v", hours("30d"))
	}
	// Anything unrecognised falls back to the default rather than erroring:
	// a chart with a sensible window beats a 400.
	for _, bad := range []string{"", "banana", "7", "-1d"} {
		if hours(bad) != 168 {
			t.Errorf("parseVeeamRange(%q) = %v hours, want the 7d default", bad, hours(bad))
		}
	}
}
