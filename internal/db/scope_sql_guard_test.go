package db

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// queriesGlob covers every sqlc source file, not just audit_log.sql: an
// unscoped read of audit_log is no safer for living in another file, and one
// already does (proxmox_task_sync.sql). These guards read the .sql sources
// rather than the generated constants because those are what a future change
// edits, and because the generated package's query strings are unexported.
const queriesGlob = "../../queries/*.sql"

// scopeClauseRe matches the whole predicate an RBAC-scoped read must carry (the NULL guard, then
// one or more `<col>cluster_id = ANY(<same narg>)`, by WHERE or AND), so a COALESCE, IS NOT
// DISTINCT FROM or an added IS NULL arm reads as unscoped. The repetition admits migration_jobs'
// two columns. Compared lowercased and whitespace-normalised; it cannot see a clause nested in
// an OR branch (scope_db_test.go holds the behaviour).
var scopeClauseRe = regexp.MustCompile(
	`(?:where|and) \(sqlc\.narg\('accessible_cluster_ids'\)::uuid\[\] is null` +
		`(?: or [a-z_]*\.?[a-z_]*cluster_id = any\(sqlc\.narg\('accessible_cluster_ids'\)::uuid\[\]\))+\)`)

// auditReadsExemptFromScope names every query that reads audit_log WITHOUT the
// caller's RBAC scope, and why that is safe. Keys are "file.sql.QueryName".
// The guard below admits a read only if it carries the clause or appears here,
// so omitting the scope stops being something a new query can do by
// inattention: it becomes a line someone has to write down and justify.
var auditReadsExemptFromScope = map[string]string{
	// Column projections rather than entry reads — they return the set of
	// distinct actions and users, never a row's cluster, resource or details.
	// Both are gated on GLOBAL view:audit by requirePerm in ListActions /
	// ListUsers, and a cluster-scoped grant never satisfies a global check
	// (internal/auth/rbac.go), so no scoped caller reaches either one.
	"portal_accounts.sql.CountPortalInvitesSince":               "counts the caller's own portal_invite rows for the hourly cap and returns a number, never a row",
	"portal_restores_engine.sql.CountGuestFirewallChangesSince": "the leader's restore engine counts staff firewall edits on one guest of one cluster since its restore was sent; it answers no user and returns a number, never a row",
	"portal_accounts.sql.CountPortalAddressInvitesSince":        "counts the portal_invite rows that mailed one address for the per-address daily cap and returns a number, never a row",
	"portal_accounts.sql.CountPasswordResetRequests":            "counts one account's password_reset_requested rows for the per-address bounds and returns numbers, never a row",
	"portal_people.sql.CountPortalMachineInvitesSince":          "counts one machine's portal_invite rows for the per-machine hourly cap and returns a number, never a row",
	"portal_activity.sql.ListPortalActivity":                    "a portal machine's own feed, pinned by the machine's cluster and VMID or id; portal routes are scoped by the machine, not RBAC",
	"portal_activity.sql.CountPortalPasswordResets":             "counts one machine's reset attempts and returns a number; portal routes are scoped by the machine, not RBAC",
	"audit_log.sql.ListDistinctAuditActions":                    "global view:audit only; returns action names, not entries",
	"audit_log.sql.ListDistinctAuditUsers":                      "global view:audit only; returns user identities, not entries",

	// Not served to a caller at all: the collector's batch dedup, which asks
	// which of the UPIDs it is holding have already been recorded. It returns
	// only UPIDs the caller supplied, runs on the background sync path with no
	// user in scope, and there is no RBAC context to apply.
	"proxmox_task_sync.sql.ListExistingAuditLogUPIDs": "collector-internal dedup; echoes back caller-supplied UPIDs, no user context",
	// POST /api/v1/tasks asks whether the UPID it was handed is on record, in
	// the one cluster its manage:task check authorized: a yes or no about the
	// caller's own value, never an entry.
	"tasks.sql.TaskUPIDOnRecord": "a yes or no about a UPID in any cluster, asked only once Proxmox has confirmed the " +
		"caller's own cluster runs it",
	"vm_imports.sql.CountRunningDiskImportsReadingStorage": "counts the running disk imports of the path cluster, which the caller holds manage:vm_import on, and returns a number, never a row",

	// One object's History: both pin the cluster with a REQUIRED cluster_id
	// argument, never a nullable filter, and the route's cluster-scoped
	// view:audit gate (registry_history.go) authorized exactly that cluster
	// before either runs — the scope is the path, not a set to stamp. A
	// global kind's objects (HistoryKind.Global) are read in every cluster,
	// behind a gate that is all GLOBAL view:audit and the kind's own view
	// permission; TestGuestHistory holds every other arm to the cluster.
	"guest_history.sql.ListGuestLifecycleEvents": "one cluster, a required arg the route's cluster-scoped view:audit Check authorized",
	"history.sql.ListHistory": "one cluster, a required arg the route's cluster-scoped view:audit gate authorized; " +
		"a global kind's objects every cluster, behind an all-GLOBAL view:audit gate",
	// Which of a folder's members its History follows past the cap: the same
	// required cluster, and back only the VMIDs the caller passed — the members
	// it may open — in order of their latest row, never a row of the log.
	"history.sql.ListMostActiveGuests": "one cluster, a required arg the route's cluster-scoped view:audit gate " +
		"authorized; returns only the caller's own VMIDs, ordered",

	// The collector's classification of a cluster's observed object changes: it
	// reads audit_log only to decide whether something on record explains a
	// change, joined on the change's own cluster, and returns nothing to a caller.
	"cluster_object_changes.sql.ClassifyClusterObjectChanges": "collector-internal; audit rows of the change's own cluster, a verdict returned to no user",
	// The same, for the changes the observer files (internal/collector/observer.go).
	"cluster_object_state.sql.ClassifyObservedChanges": "collector-internal; audit rows of the change's own cluster, a verdict returned to no user",
	// And for the global kinds' rows, which name no cluster: audit rows of the
	// object's own type and id.
	"cluster_object_state.sql.ClassifyGlobalObjectChanges": "collector-internal; audit rows of the global object's own type and id, a verdict returned to no user",
	// The realm syncs whose logs the observer reads (internal/collector/realm_sync_log.go):
	// audit_log only decides which of one cluster's task rows count, by whether that
	// cluster's own row carries the UPID, and nothing of it is returned.
	"cluster_object_state.sql.ListRealmSyncTasks": "collector-internal; one cluster by a required arg, tests only that its own audit row carries the UPID, no user context",

	// The collector marking the per-node reloads of an SDN apply: it reads and
	// rewrites one cluster's own rows, named by a required argument, and returns
	// a count to nobody.
	"proxmox_task_sync.sql.LinkSDNApplyNodeTasks": "collector-internal; one cluster by a required arg, rewrites its own rows, no user context",
	// The collector linking the tasks Proxmox ran as parts of one action: the same.
	"proxmox_task_sync.sql.LinkMigrationTargetStarts": "collector-internal; one cluster by a required arg, rewrites its own rows, no user context",
	"proxmox_task_sync.sql.LinkHAWorkerTasks":         "collector-internal; one cluster by a required arg, rewrites its own rows, no user context",

	// The scheduled LDAP sync asking how its directory's last sync ended, to decide
	// whether its own row is routine (000158): one config's ldap_sync rows, which
	// name no cluster, and a failure class returned to no user.
	"audit_log.sql.GetLastLDAPSyncFailure": "scheduler-internal; one LDAP config's newest ldap_sync row, a failure class returned to no user",

	// The task outcomes of an audit page: read by the ids of the rows the
	// scoped ListAuditLogAdvanced just returned, so the scope is that query's.
	"audit_log.sql.ListAuditTaskOutcomes": "by the ids of a page the scoped ListAuditLogAdvanced returned; a status per row",
	// The digest's task counts: one cluster by a required arg, audit_log only
	// tested for whether an HA request has a linked worker, and counts returned.
	"tasks.sql.CountTaskHistoryByStatusInWindow": "one cluster by a required arg; audit_log only tests an HA request's link, counts returned",
	// The SDN lock: read for force-release's likely holder, never served to a caller.
	"audit_log.sql.GetLatestSDNLockAction": "force-release's likely holder: filtered to the path's cluster (manage:network there) and written only into that cluster's own audit row",
}

// readsAuditLogRe identifies a query that reads audit_log, through FROM or a
// JOIN, schema-qualified or quoted. INSERTs have no FROM/JOIN and so are never
// treated as reads.
var readsAuditLogRe = regexp.MustCompile(`(?i)\b(?:from|join)\s+(?:public\.)?"?audit_log"?\b`)

// bareNullClusterRe finds a bare `cluster_id IS NULL` column test. The leading
// class keeps it off the unrelated `sqlc.narg('cluster_id')::uuid IS NULL`
// filter guards, where the identifier is followed by `')` rather than space.
var bareNullClusterRe = regexp.MustCompile(`(?i)(?:^|[\s(])(?:a\.)?cluster_id\s+is\s+null`)

// TestAuditScopeSQL_EveryReadIsScopedOrExempt is the guard that survives
// growth: it enumerates the audit_log reads across queries/ rather than
// checking a fixed list, so a query added tomorrow — in any query file — is
// covered the day it lands.
func TestAuditScopeSQL_EveryReadIsScopedOrExempt(t *testing.T) {
	t.Parallel()

	for name, body := range namedSQLQueries(t) {
		if !readsAuditLogRe.MatchString(body) {
			continue // INSERT, or a query against some other table
		}
		scoped := hasScopeClause(body)
		reason, exempt := auditReadsExemptFromScope[name]

		switch {
		case scoped && exempt:
			t.Errorf("%s carries the accessible_cluster_ids scope AND is listed in "+
				"auditReadsExemptFromScope (%q). Drop the exemption — it now reads as "+
				"permission to remove a clause that is doing real work.", name, reason)
		case !scoped && !exempt:
			t.Errorf("%s reads audit_log without the caller's RBAC scope.\n"+
				"\tAdd\n\t\tAND (sqlc.narg('accessible_cluster_ids')::uuid[] IS NULL\n"+
				"\t\t     OR cluster_id = ANY(sqlc.narg('accessible_cluster_ids')::uuid[]))\n"+
				"\tand feed it from clusterAccess.ScopedIDs(), or record in "+
				"auditReadsExemptFromScope why this read is safe unscoped.\n\nquery:\n%s",
				name, body)
		}
	}
}

// TestScopeSQL_ScopedClausesExcludeNullCluster: on a nullable cluster column a NULL is a global
// row only global view may read, and `cluster_id = ANY(array)` drops it by three-valued logic.
// Applied to every query carrying the clause, since a NULL-admitting "repair" would hand every
// global row to every scoped user. This pins the shape; scope_db_test.go pins the behaviour.
func TestScopeSQL_ScopedClausesExcludeNullCluster(t *testing.T) {
	t.Parallel()

	queries := namedSQLQueries(t)

	scopedFound := 0
	for name, body := range queries {
		if !hasScopeClause(body) {
			continue
		}
		scopedFound++
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			stripped := stripSQLComments(body)
			if loc := bareNullClusterRe.FindStringIndex(stripped); loc != nil {
				t.Fatalf("%s carries the RBAC scope clause and also tests %q.\n"+
					"\tA NULL cluster column marks a GLOBAL row, readable only by a holder of\n"+
					"\tthe global view permission. `cluster_id = ANY(...)` already yields NULL\n"+
					"\tfor those rows, so a scoped caller never matches one. Adding an IS NULL\n"+
					"\tdisjunct hands every global row to every cluster-scoped user.",
					name, strings.TrimSpace(stripped[loc[0]:loc[1]]))
			}
		})
	}

	if scopedFound == 0 {
		t.Fatal("no query carried the scope clause — either the matcher broke or the " +
			"scoping was reverted wholesale; either way this guard was passing vacuously")
	}

	// The clause is only worth pinning if the reads that must carry it do. Each
	// backs a list endpoint that serves cluster-scoped callers.
	for _, name := range []string{
		"audit_log.sql.ListAuditLogAdvanced",
		"audit_log.sql.CountAuditLogAdvanced",
		"audit_log.sql.ListRecentAuditLogEnriched",
		"tasks.sql.ListTaskHistoryFiltered",
		"tasks.sql.CountTaskHistoryFiltered",
		"alerts.sql.ListAlertRules",
		"alerts.sql.ListAlertHistoryFiltered",
		"migrations.sql.ListMigrationJobs",
		"reports.sql.ListReportSchedules",
		"reports.sql.ListReportRuns",
	} {
		if body, ok := queries[name]; !ok || !hasScopeClause(body) {
			t.Errorf("%s must carry the accessible_cluster_ids scope clause — it backs a "+
				"list endpoint that serves cluster-scoped callers", name)
		}
	}
}

// hasScopeClause reports whether a query body carries the scope predicate in
// its canonical shape.
//
// Comments are stripped first, so a one-line `-- AND (…)` comment-out reads as
// unscoped rather than as scoped — the failure direction that matters.
func hasScopeClause(body string) bool {
	normalized := strings.ToLower(strings.Join(strings.Fields(stripSQLComments(body)), " "))
	return scopeClauseRe.MatchString(normalized)
}

// stripSQLComments removes `--`-to-end-of-line comments. String literals
// containing `--` would be truncated too; none exist in queries/, and the
// error is in the safe direction — losing text can only make a clause look
// absent, never present.
func stripSQLComments(body string) string {
	lines := strings.Split(body, "\n")
	for i, line := range lines {
		if idx := strings.Index(line, "--"); idx >= 0 {
			lines[i] = line[:idx]
		}
	}
	return strings.Join(lines, "\n")
}

// namedSQLQueries indexes every sqlc query in queries/ by
// "file.sql.QueryName". A body runs from the `-- name:` annotation to the
// terminating semicolon, so the prose block introducing the NEXT query is not
// read as part of this one — which matters here, since those blocks quote the
// very SQL these assertions search for.
func namedSQLQueries(t *testing.T) map[string]string {
	t.Helper()

	paths, err := filepath.Glob(queriesGlob)
	if err != nil {
		t.Fatalf("glob %s: %v", queriesGlob, err)
	}
	if len(paths) == 0 {
		t.Fatalf("no query files matched %s", queriesGlob)
	}

	nameRe := regexp.MustCompile(`^--\s*name:\s*(\S+)`)
	queries := make(map[string]string)

	for _, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		prefix := filepath.Base(path) + "."

		current := ""
		var body strings.Builder
		flush := func() {
			if current != "" {
				queries[prefix+current] = body.String()
			}
			body.Reset()
			current = ""
		}

		for _, line := range strings.Split(string(raw), "\n") {
			if m := nameRe.FindStringSubmatch(line); m != nil {
				flush()
				current = m[1]
				continue
			}
			if current == "" {
				continue
			}
			if end := statementEnd(line); end >= 0 {
				body.WriteString(line[:end+1])
				flush()
				continue
			}
			body.WriteString(line)
			body.WriteString("\n")
		}
		flush()
	}

	if len(queries) == 0 {
		t.Fatalf("no `-- name:` annotations found under %s", queriesGlob)
	}
	return queries
}

// statementEnd returns the index of the semicolon that terminates a statement
// on this line, or -1. Semicolons inside single-quoted literals are skipped —
// otherwise `WHERE action = 'a;b'` would truncate the body early and the query
// could drop out of the guard's view entirely.
func statementEnd(line string) int {
	inLiteral := false
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case '\'':
			// '' inside a literal is an escaped quote, which this toggle
			// handles correctly: it closes and immediately reopens.
			inLiteral = !inLiteral
		case '-':
			if !inLiteral && i+1 < len(line) && line[i+1] == '-' {
				return -1 // rest of the line is a comment
			}
		case ';':
			if !inLiteral {
				return i
			}
		}
	}
	return -1
}

// A reassigned disk's audit row is filed under the source guest and names the
// receiving guest in details.target_vmid; History's guest arm for clones must
// read it for that guest, or the observer hides a change nothing else shows.
func TestGuestHistoryArmReadsReassignTargets(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("../../queries/history.sql")
	if err != nil {
		t.Fatal(err)
	}
	_, arm, _ := strings.Cut(string(raw), "'clone'::text")
	arm, _, _ = strings.Cut(arm, "UNION ALL")
	for _, want := range []string{"'disk_reassign'", "'volume_reassign'", "details->>'target_vmid' = g.vmid::text"} {
		if !strings.Contains(arm, want) {
			t.Errorf("History's clone arm does not read %s", want)
		}
	}
}
