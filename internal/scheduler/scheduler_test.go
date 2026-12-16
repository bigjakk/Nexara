package scheduler

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// fakeClaimer is a minimal dueTaskClaimer used to assert that
// claimDueTasks wires the standard guard/stale constants through to
// the underlying query and to inject errors/panics.
type fakeClaimer struct {
	gotArg   db.ClaimDueTasksParams
	gotCalls int
	rows     []db.ScheduledTask
	err      error
	panicVal any
}

func (f *fakeClaimer) ClaimDueTasks(_ context.Context, arg db.ClaimDueTasksParams) ([]db.ScheduledTask, error) {
	f.gotArg = arg
	f.gotCalls++
	if f.panicVal != nil {
		panic(f.panicVal)
	}
	return f.rows, f.err
}

func TestClaimDueTasks_PassesGuardAndStaleConstants(t *testing.T) {
	t.Parallel()

	claimer := &fakeClaimer{}
	busy := []uuid.UUID{uuid.New()}
	if _, err := claimDueTasks(context.Background(), claimer, busy); err != nil {
		t.Fatalf("claimDueTasks: unexpected error: %v", err)
	}

	if claimer.gotCalls != 1 {
		t.Fatalf("ClaimDueTasks called %d times, want 1", claimer.gotCalls)
	}
	if claimer.gotArg.GuardSeconds != taskClaimGuardSeconds {
		t.Errorf("GuardSeconds = %v, want %v", claimer.gotArg.GuardSeconds, taskClaimGuardSeconds)
	}
	if claimer.gotArg.StaleSeconds != taskClaimStaleSeconds {
		t.Errorf("StaleSeconds = %v, want %v", claimer.gotArg.StaleSeconds, taskClaimStaleSeconds)
	}
	if !slices.Equal(claimer.gotArg.BusyClusterIds, busy) {
		t.Errorf("BusyClusterIds = %v, want %v", claimer.gotArg.BusyClusterIds, busy)
	}
}

func TestClaimDueTasks_PropagatesError(t *testing.T) {
	t.Parallel()

	wantErr := errors.New("db unreachable")
	claimer := &fakeClaimer{err: wantErr}

	rows, err := claimDueTasks(context.Background(), claimer, nil)
	if !errors.Is(err, wantErr) {
		t.Fatalf("err = %v, want %v", err, wantErr)
	}
	if rows != nil {
		t.Errorf("rows = %v, want nil on error", rows)
	}
}

func TestClaimDueTasks_GuardCoversStaleWindow(t *testing.T) {
	t.Parallel()

	// Invariant the SQL relies on: while a claim is in flight, the row's
	// next_run_at sits past `now() + guard`, AND its last_run_at is
	// fresh enough that the stale-recovery branch doesn't fire. If guard
	// were shorter than stale, a non-crashed run could be re-claimed by
	// another tick after `guard` seconds even though the runner is still
	// healthy. Locking guard >= stale here is what stops that from
	// drifting if someone tunes one constant in isolation later.
	if taskClaimGuardSeconds < taskClaimStaleSeconds {
		t.Fatalf("taskClaimGuardSeconds (%d) must be >= taskClaimStaleSeconds (%d) "+
			"to prevent re-claim of an in-flight task before the stale-recovery threshold",
			taskClaimGuardSeconds, taskClaimStaleSeconds)
	}
}

// TestSchedulerRun_RecoversFromClaimPanic exercises the deferred recover at the
// top of Run(): the claim panics, and Run must return rather than take the
// scheduler goroutine down with it.
//
// The claim is asserted to have been REACHED, so a panic somewhere earlier —
// Run settles dispatched runs first — cannot pass for this one. The second
// case makes the settle panic as well: its own recover has to absorb that, or
// the claim is never reached at all.
func TestSchedulerRun_RecoversFromClaimPanic(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		panicking map[string]string
	}{
		{"the claim panics", map[string]string{"ClaimDueTasks": "claim exploded"}},
		{"the settle and the claim panic", map[string]string{
			"ReconcileDispatchedScheduledTasks": "settle exploded",
			"ClaimDueTasks":                     "claim exploded",
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			recorder := &queryOrderRecorder{panicking: tt.panicking}
			s := &Scheduler{
				queries: db.New(recorder),
				logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
			}
			// A missing or broken recover propagates the panic from here and
			// fails the test with a stack trace.
			s.Run(context.Background())
			if !slices.Contains(recorder.names, "ClaimDueTasks") {
				t.Errorf("Run sent %v and never reached the claim, so the recover under test was not exercised",
					recorder.names)
			}
		})
	}
}

// --- Scheduled snapshot names ---

// newPVEStub is a stand-in Proxmox that records every request it receives.
//
// It answers with an EMPTY UPID deliberately. executeSnapshot hands a non-empty
// one to s.trackTask, which writes a task_history row and an audit entry — so a
// realistic UPID would drag a database into a test about whether the request is
// sent at all. trackTask returns immediately on an empty UPID, which keeps the
// success path reachable with a zero-valued Scheduler. (executeTask records
// such a run as failed — nothing came back to follow — but these tests call
// executeSnapshot, which only reports what Proxmox answered.)
func newPVEStub(t *testing.T) (*httptest.Server, *[]string) {
	t.Helper()
	return newPVEStubAnswering(t, http.StatusOK, `{"data":""}`)
}

// newPVEStubAnswering is newPVEStub with the answer chosen: the UPID of a task
// Proxmox started, or an error status for a call it refused. Tests that give
// it a UPID run the Scheduler over a taskRunRecorder, which takes the
// task_history and audit rows trackTask writes for it.
func newPVEStubAnswering(t *testing.T, status int, body string) (*httptest.Server, *[]string) {
	t.Helper()
	return newPVEStubFunc(t, func(*http.Request) (int, string) { return status, body })
}

// newPVEStubFunc is newPVEStub answering each request with what answer returns
// for it. The form is read before answer runs, so a request that answer holds
// still sees its client hang up.
func newPVEStubFunc(t *testing.T, answer func(*http.Request) (int, string)) (*httptest.Server, *[]string) {
	t.Helper()
	var mu sync.Mutex
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		mu.Lock()
		seen = append(seen, r.Method+" "+r.RequestURI+" snapname="+r.PostForm.Get("snapname"))
		mu.Unlock()
		status, body := answer(r)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv, &seen
}

// UPIDs the stub hands back for a task it "started". Placeholder node and
// token names; the fields only need to have Proxmox's shape.
const (
	snapshotUPID = "UPID:pve-01:0000A1B2:0001C3D4:66F4E3C0:qmsnapshot:100:nexara@pve!api:"
	rebootUPID   = "UPID:pve-01:0000A1B3:0001C3D5:66F4E3C1:qmreboot:100:nexara@pve!api:"
)

// upidBody is the answer to a call that started the task upid.
func upidBody(upid string) string { return `{"data":"` + upid + `"}` }

func newStubPVEClient(t *testing.T, serverURL string) *proxmox.Client {
	t.Helper()
	c, err := proxmox.NewClient(proxmox.ClientConfig{
		BaseURL:     serverURL,
		TokenID:     "nexara@pve!api",
		TokenSecret: "secret-token-value",
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	return c
}

// TestMain runs the WHOLE package with the local clock in a synthetic zone, 90
// minutes east of UTC, because a snapshot run keeps two clocks apart: its
// recorded time and its cron are on the server's local clock, and its
// snapshot's name is in UTC. On a host whose local zone is UTC — CI's, and this
// image's by default — the two read alike, and no test here could tell one from
// the other. It is set before m.Run, so before any test, or any goroutine a
// test starts, reads it. No zone in use today has a 90-minute offset.
func TestMain(m *testing.M) {
	time.Local = time.FixedZone("synthetic", 90*60)
	m.Run()
}

// runAt is a fixed run start (snapshot names derive from it): 02:00 UTC, handed over in a
// synthetic zone 90 minutes east, as TestMain sets the local clock. A name must read 020000 (UTC);
// one formatted in runAt's zone or on the local clock reads 033000 and fails. No zone in use has
// a 90-minute offset, so a UTC host cannot hide the mistake.
var runAt = time.Date(2026, time.September, 26, 2, 0, 0, 0, time.UTC).In(time.FixedZone("synthetic", 90*60))

// TestExecuteSnapshot_ASecondRunWithATypedNameTakesANewName: snap_name sent verbatim made every
// run after the first fail (a guest holds each name once; PVE refuses inside the worker, so the
// stub cannot). So no run of a twice-daily task may ask for an earlier run's name; the 14:00
// run catches a 12-hour clock.
func TestExecuteSnapshot_ASecondRunWithATypedNameTakesANewName(t *testing.T) {
	t.Parallel()

	runs := []time.Time{runAt, runAt.Add(12 * time.Hour), runAt.AddDate(0, 0, 1)}

	tests := []struct {
		name         string
		resourceType string
		params       string
		want         []string
	}{
		{"a typed name on a VM", "vm", `{"snap_name":"nightly"}`,
			[]string{"nightly-20260926-020000", "nightly-20260926-140000", "nightly-20260927-020000"}},
		{"a typed name on a container", "ct", `{"snap_name":"nightly"}`,
			[]string{"nightly-20260926-020000", "nightly-20260926-140000", "nightly-20260927-020000"}},
		// The case that always worked, kept beside the typed one so the two
		// visibly get the same treatment: "auto" is just the default prefix.
		{"no name at all", "vm", `{}`,
			[]string{"auto-20260926-020000", "auto-20260926-140000", "auto-20260927-020000"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			srv, seen := newPVEStub(t)
			client := newStubPVEClient(t, srv.URL)
			s := &Scheduler{}
			task := db.ScheduledTask{
				ResourceType: tt.resourceType,
				ResourceID:   "100",
				Node:         "pve-01",
				Action:       "snapshot",
				// Documentation only: executeSnapshot never reads Schedule.
				// It is the cron that fires at runAt and twelve hours on, on
				// this package's local clock (TestMain) — 03:30 and 15:30
				// there, 02:00 and 14:00 UTC.
				Schedule: "30 3,15 * * *",
				Params:   []byte(tt.params),
			}

			for i, at := range runs {
				if _, err := s.executeSnapshot(context.Background(), client, task, at); err != nil {
					t.Fatalf("run %d: executeSnapshot(%s) = %v, want nil", i+1, tt.params, err)
				}
			}
			if len(*seen) != len(runs) {
				t.Fatalf("%d runs issued %d requests %v, want exactly %d", len(runs), len(*seen), *seen, len(runs))
			}

			taken := map[string]int{}
			for i, request := range *seen {
				name := snapnameOf(t, request)
				if earlier, dup := taken[name]; dup {
					t.Fatalf("runs %d and %d both asked Proxmox for a snapshot named %q; the guest holds it "+
						"after the first, so the later run's task fails with \"snapshot name '%s' already used\"",
						earlier+1, i+1, name, name)
				}
				taken[name] = i
				if name != tt.want[i] {
					t.Errorf("run %d took %q, want %q — the stored name followed by the run's date and time in UTC",
						i+1, name, tt.want[i])
				}
			}
		})
	}
}

// taskRunRecorder is a db.DBTX that stands in for the database while the
// scheduler runs a task. It records every UPDATE of a scheduled_tasks row —
// which sqlc query sent it and the value bound to each column — takes the two
// inserts trackTask makes for a task a run started, answers Run's settle with
// nothing and its claims from claims, and answers anything else with an error.
// Safe for the goroutines Run starts per cluster.
//
// err keeps the reason for a refusal: finishTaskRun only logs a failed write,
// to a logger the test discards, so without it every refusal would read as a
// bare "recorded 0 times".
type taskRunRecorder struct {
	mu sync.Mutex
	// claims answers ClaimDueTasks, one entry per claim and none after them;
	// claimedOut is the clusters each claim was told to leave out.
	claims     [][]db.ScheduledTask
	claimedOut [][]uuid.UUID
	writes     []runWrite
	// historyInserts counts InsertTaskHistory calls — trackTask recording the
	// task a run started, which is what the reconcile later reads.
	historyInserts int
	err            error
	// nodeLookups is every node executeTask asked about, as "cluster/node".
	// strangers are the ones the cluster does not hold; every other node is a
	// member. A non-nil nodeLookupErr answers every question instead.
	nodeLookups   []string
	strangers     []string
	nodeLookupErr error
	// sessionPurges counts DeleteExpiredSessions calls.
	sessionPurges int
	// pendingRemoved is what DeleteStalePendingAccounts answers; auditRows counts the audit
	// inserts and routineAudit those written as routine.
	pendingRemoved []uuid.UUID
	auditRows      int
	routineAudit   int
}

// runWrite is one UPDATE of a scheduled_tasks row: the sqlc query that sent it,
// and the value bound to each column the statement names as `column = $N`.
type runWrite struct {
	query string
	cols  map[string]any
}

var (
	// queryNameRe reads the name sqlc writes at the head of every statement.
	queryNameRe = regexp.MustCompile(`^-- name: (\w+)`)
	// columnParamRe finds each `column = $N`, in the SET list and the WHERE,
	// so the recorder reads each value by its column rather than by position:
	// a reordered query cannot quietly hand a test a different column's value.
	columnParamRe = regexp.MustCompile(`(\w+)\s*=\s*\$(\d+)`)
)

func (r *taskRunRecorder) Exec(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch {
	case strings.Contains(sql, "INSERT INTO audit_log"):
		r.auditRows++
		if routine, _ := args[len(args)-1].(bool); routine {
			r.routineAudit++
		}
		return pgconn.NewCommandTag("INSERT 0 1"), nil
	case strings.Contains(sql, "-- name: DeleteExpiredSessions "):
		r.sessionPurges++
		return pgconn.NewCommandTag("DELETE 3"), nil
	case strings.Contains(sql, "UPDATE scheduled_tasks"):
		w, err := parseRunWrite(sql, args)
		if err != nil {
			r.err = err
			return pgconn.CommandTag{}, err
		}
		r.writes = append(r.writes, w)
		return pgconn.NewCommandTag("UPDATE 1"), nil
	}
	r.err = fmt.Errorf("unexpected statement: %s", sql)
	return pgconn.CommandTag{}, r.err
}

// parseRunWrite pairs each `column = $N` in a scheduled_tasks UPDATE with the
// argument bound to it.
func parseRunWrite(sql string, args []any) (runWrite, error) {
	name := queryNameRe.FindStringSubmatch(sql)
	if name == nil {
		return runWrite{}, fmt.Errorf("statement carries no sqlc query name: %s", sql)
	}
	w := runWrite{query: name[1], cols: map[string]any{}}
	for _, m := range columnParamRe.FindAllStringSubmatch(sql, -1) {
		n, _ := strconv.Atoi(m[2])
		if n < 1 || n > len(args) {
			return runWrite{}, fmt.Errorf("%s binds %s to $%d but %d args were passed", w.query, m[1], n, len(args))
		}
		w.cols[m[1]] = args[n-1]
	}
	return w, nil
}

func (r *taskRunRecorder) Query(_ context.Context, sql string, args ...any) (pgx.Rows, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch {
	case strings.Contains(sql, "-- name: ReconcileDispatchedScheduledTasks "):
		return &structRows{}, nil
	case strings.Contains(sql, "-- name: ListStalePendingAccountCandidates "), strings.Contains(sql, "-- name: DeleteStalePendingAccounts "):
		rows := make([]any, 0, len(r.pendingRemoved))
		for _, id := range r.pendingRemoved {
			rows = append(rows, struct{ ID uuid.UUID }{id})
		}
		return &structRows{rows: rows}, nil
	case strings.Contains(sql, "-- name: ClaimDueTasks "):
		var out []uuid.UUID
		for _, a := range args {
			if ids, ok := a.([]uuid.UUID); ok {
				out = ids
			}
		}
		r.claimedOut = append(r.claimedOut, out)
		var rows []any
		if n := len(r.claimedOut); n <= len(r.claims) {
			for _, t := range r.claims[n-1] {
				rows = append(rows, t)
			}
		}
		return &structRows{rows: rows}, nil
	}
	r.err = fmt.Errorf("unexpected query: %s", sql)
	return nil, r.err
}

func (r *taskRunRecorder) QueryRow(_ context.Context, sql string, args ...any) pgx.Row {
	r.mu.Lock()
	defer r.mu.Unlock()
	if strings.Contains(sql, "INSERT INTO task_history") {
		r.historyInserts++
		return insertedRow{}
	}
	if strings.Contains(sql, "-- name: GetNodeByClusterAndName ") {
		cluster, _ := args[0].(uuid.UUID)
		name, _ := args[1].(string)
		r.nodeLookups = append(r.nodeLookups, cluster.String()+"/"+name)
		switch {
		case r.nodeLookupErr != nil:
			return errRow{r.nodeLookupErr}
		case slices.Contains(r.strangers, name):
			return errRow{pgx.ErrNoRows}
		}
		return insertedRow{}
	}
	panic("unexpected query row: " + sql)
}

// errRow is a row that answers err.
type errRow struct{ err error }

func (r errRow) Scan(...any) error { return r.err }

// insertedRow answers InsertTaskHistory's RETURNING. trackTask discards the
// row, so nothing needs scanning into it.
type insertedRow struct{}

func (insertedRow) Scan(...any) error { return nil }

// onlyWrite is the one scheduled_tasks write a run made. A run records itself
// exactly once, whatever happened to it.
func (r *taskRunRecorder) onlyWrite(t *testing.T) runWrite {
	t.Helper()
	if r.err != nil || len(r.writes) != 1 {
		t.Fatalf("the run was recorded %d times, want once (recorder error: %v)", len(r.writes), r.err)
	}
	return r.writes[0]
}

// text reads a nullable text column the write bound: its value, and whether it
// is non-NULL. A write that does not bind the column at all fails the test —
// "not written" and "written NULL" are different outcomes on a row that still
// holds the previous run's value.
func (w runWrite) text(t *testing.T, col string) (value string, valid bool) {
	t.Helper()
	v, ok := w.cols[col]
	if !ok {
		t.Fatalf("%s does not write %s", w.query, col)
	}
	tv, ok := v.(pgtype.Text)
	if !ok {
		t.Fatalf("%s binds %s as %T, want pgtype.Text", w.query, col, v)
	}
	return tv.String, tv.Valid
}

// newRecordingScheduler is a Scheduler whose database is recorder.
func newRecordingScheduler(recorder *taskRunRecorder) *Scheduler {
	return &Scheduler{
		queries: db.New(recorder),
		logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
}

// TestExecuteTask_NamesTheSnapshotForTheRunItRecords: executeTask must pass each run's own start,
// which is also last_run_at, so the name is the prefix composed with now. It holds two clocks
// apart (TestMain's synthetic zone): last_run_at and the cron are local, only the name is UTC.
// The expected name comes from proxmox.TimestampedSnapshotName, whose conversion runAt's tests hold.
func TestExecuteTask_NamesTheSnapshotForTheRunItRecords(t *testing.T) {
	t.Parallel()

	srv, seen := newPVEStubAnswering(t, http.StatusOK, upidBody(snapshotUPID))
	recorder := &taskRunRecorder{}
	s := newRecordingScheduler(recorder)
	task := db.ScheduledTask{
		ID:           uuid.New(),
		ResourceType: "vm",
		ResourceID:   "100",
		Node:         "pve-01",
		Action:       "snapshot",
		Schedule:     "0 2 * * *",
		Params:       []byte(`{"snap_name":"nightly"}`),
	}

	before := time.Now()
	s.executeTask(context.Background(), newStubPVEClient(t, srv.URL), task)
	after := time.Now()

	write := recorder.onlyWrite(t)
	lastRunAt, ok := write.cols["last_run_at"].(pgtype.Timestamptz)
	if !ok {
		t.Fatalf("the run's write binds no last_run_at timestamp: %v", write.cols)
	}
	recorded := lastRunAt.Time
	if !lastRunAt.Valid || recorded.Before(before) || recorded.After(after) {
		t.Fatalf("last_run_at = %v (valid %v), want the time of this run, between %v and %v",
			recorded, lastRunAt.Valid, before, after)
	}
	// time.Now() carries time.Local and a UTC conversion carries time.UTC, a
	// different pointer, so this holds the zone even on a host whose local
	// zone is UTC.
	if recorded.Location() != time.Local {
		t.Errorf("the run's clock is in %v, want the server's local zone", recorded.Location())
	}
	// Every check below that tells the local clock from UTC passes either way
	// while the two read alike, so it must not be UTC here.
	if _, offset := time.Now().Zone(); offset == 0 {
		t.Fatalf("the package's local clock (%v) sits at UTC's offset, so nothing read on it can be told "+
			"from UTC; TestMain must put it off UTC", time.Local)
	}

	// The cron fires on the local clock. The expectation is worked out here,
	// not by cronspec, so that a cron read on the wrong clock anywhere between
	// finishTaskRun and robfig cannot pass by agreeing with itself.
	nextRunAt, ok := write.cols["next_run_at"].(pgtype.Timestamptz)
	if !ok || !nextRunAt.Valid {
		t.Fatalf("the run's write binds no next_run_at timestamp: %v", write.cols)
	}
	local := recorded.In(time.Local)
	wantNext := time.Date(local.Year(), local.Month(), local.Day(), 2, 0, 0, 0, time.Local)
	if !wantNext.After(recorded) {
		wantNext = wantNext.AddDate(0, 0, 1)
	}
	if !nextRunAt.Time.Equal(wantNext) {
		t.Errorf("next_run_at = %v, want %v — %q's next 02:00 on the server's local clock",
			nextRunAt.Time, wantNext, task.Schedule)
	}

	if len(*seen) != 1 {
		t.Fatalf("the run issued %d requests %v, want exactly 1", len(*seen), *seen)
	}
	if got, want := snapnameOf(t, (*seen)[0]), proxmox.TimestampedSnapshotName("nightly", recorded); got != want {
		t.Errorf("the run asked for %q, want %q — the prefix with the start time the run recorded, in UTC", got, want)
	}
}

// snapnameOf reads the snapname a stub-recorded request carried.
func snapnameOf(t *testing.T, request string) string {
	t.Helper()
	_, name, found := strings.Cut(request, " snapname=")
	if !found {
		t.Fatalf("request %q carries no snapname", request)
	}
	return name
}

// TestScheduledSnapshotName pins the composition on its own, including the cut
// that keeps a row written before the 24-character budget running.
func TestScheduledSnapshotName(t *testing.T) {
	t.Parallel()

	budget := proxmox.SnapshotNamePrefixMaxLen
	tests := []struct {
		name   string
		stored string
		want   string
		why    string
	}{
		{"empty", "", "auto-20260926-020000", "the default prefix"},
		{"the portal's reserved prefix", "portal", "auto-20260926-020000", "a schedule saved before the API refused it"},
		{"a longer reserved prefix", "Portal-x", "auto-20260926-020000", "compared without case"},
		{"a typed prefix", "nightly", "nightly-20260926-020000", "the stored value is a prefix"},
		{"a one-letter prefix", "a", "a-20260926-020000",
			"Proxmox refuses a one-letter NAME, not a one-letter prefix of a longer one"},
		{"a reserved word", "current", "current-20260926-020000",
			"Proxmox reserves the whole name current, and this name is not it"},
		{"exactly the budget", strings.Repeat("b", budget),
			strings.Repeat("b", budget) + "-20260926-020000", "24 characters fit whole"},
		{"one over the budget", strings.Repeat("c", budget) + "x",
			strings.Repeat("c", budget) + "-20260926-020000",
			"a row stored before the budget existed is cut rather than left failing"},
		{"the old 40-character maximum", "a" + strings.Repeat("d", 39),
			"a" + strings.Repeat("d", budget-1) + "-20260926-020000",
			"what the API accepted while the name was sent verbatim"},
		{"a pre-v1.14.0 row of any length", strings.Repeat("e", 200),
			strings.Repeat("e", budget) + "-20260926-020000", "nothing capped the name before v1.14.0"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := scheduledSnapshotName(tt.stored, runAt)
			if got != tt.want {
				t.Errorf("scheduledSnapshotName(%q) = %q, want %q (%s)", tt.stored, got, tt.want, tt.why)
			}
			// Whatever the stored length, what is sent must be a name the
			// client lets through — for both guest kinds.
			for _, kind := range []proxmox.SnapshotGuestKind{proxmox.QemuSnapshot, proxmox.LXCSnapshot} {
				if err := proxmox.ValidateSnapshotName(kind, got); err != nil {
					t.Errorf("scheduledSnapshotName(%q) = %q, which the %s client refuses: %v",
						tt.stored, got, kind, err)
				}
			}
		})
	}
}

// TestExecuteSnapshot_RefusesAStoredNameProxmoxWouldReject: params is an unschema'd jsonb, once
// filled from free text, so a row can hold a name with a character Proxmox never allows (reserved
// words and length are now made legal by the date and cut). The fix is the client's, so the
// assertion is that the stub saw NOTHING, not the error text.
func TestExecuteSnapshot_RefusesAStoredNameProxmoxWouldReject(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		resourceType string
		params       string
		why          string
	}{
		{"a name with a space", "ct", `{"snap_name":"my snap"}`,
			"not a legal pve-configid"},
		{"a name with a dot", "vm", `{"snap_name":"nightly.1"}`,
			"not a legal pve-configid"},
		{"a name starting with a digit", "vm", `{"snap_name":"1nightly"}`,
			"pve-configid starts with a letter"},
		{"a name starting with an underscore", "ct", `{"snap_name":"_nightly"}`,
			"pve-configid starts with a letter"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			srv, seen := newPVEStub(t)
			s := &Scheduler{}
			task := db.ScheduledTask{
				ResourceType: tt.resourceType,
				ResourceID:   "100",
				Node:         "pve-01",
				Action:       "snapshot",
				Params:       []byte(tt.params),
			}

			_, err := s.executeSnapshot(context.Background(), newStubPVEClient(t, srv.URL), task, runAt)
			// The sentinel, not merely "an error": the stub answers 200 to
			// everything, so a refusal arriving for some unrelated reason —
			// a params unmarshal, an unhandled resource type — would satisfy
			// a bare non-nil check and leave this green while the name rule
			// it is named for had stopped running.
			if !errors.Is(err, proxmox.ErrInvalidInput) {
				t.Errorf("executeSnapshot(%s) = %v, want a refusal wrapping ErrInvalidInput (%s)",
					tt.params, err, tt.why)
			}
			if len(*seen) != 0 {
				t.Errorf("executeSnapshot(%s) reached Proxmox as %v; the task must fail before "+
					"it is dispatched, not on every fire", tt.params, *seen)
			}
		})
	}
}

// TestExecuteSnapshot_DispatchesNamesProxmoxAccepts is the other half, and it
// is what stops the test above passing against an executeSnapshot that refuses
// everything.
//
// The auto-generated fallback is included because it is what fires for every
// task whose snap_name was left blank — by far the common case — and a cap or
// shape rule that refused it would take the whole feature down. The reserved
// words are included because a row can hold one (the API refused them only
// while the name was sent verbatim), and with the date added none of them is
// the whole name Proxmox reserves.
func TestExecuteSnapshot_DispatchesNamesProxmoxAccepts(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		resourceType string
		params       string
		wantSnapPart string
		// wantGuestPath is the guest-family segment the request must carry.
		// Asserting the name alone left the resource_type -> family binding
		// unchecked: scheduledResourceTypes maps the wire value to a family
		// and executeSnapshot switches the family to a client call, so the
		// two halves can be transposed. Swap the map's values and a container
		// snapshot goes to the qemu endpoint while every snapname assertion
		// still passes.
		wantGuestPath string
	}{
		{"an ordinary VM prefix", "vm", `{"snap_name":"nightly"}`, "snapname=nightly-20260926-020000", "/qemu/100/"},
		{"an ordinary container prefix", "ct", `{"snap_name":"nightly"}`, "snapname=nightly-20260926-020000", "/lxc/100/"},
		{"current on a VM", "vm", `{"snap_name":"current"}`, "snapname=current-20260926-020000", "/qemu/100/"},
		{"current on a container", "ct", `{"snap_name":"current"}`, "snapname=current-20260926-020000", "/lxc/100/"},
		{"pending on a VM", "vm", `{"snap_name":"Pending"}`, "snapname=Pending-20260926-020000", "/qemu/100/"},
		{"vzdump on a container", "ct", `{"snap_name":"vzdump"}`, "snapname=vzdump-20260926-020000", "/lxc/100/"},
		{"a stored name over the budget", "vm", `{"snap_name":"` + strings.Repeat("a", 41) + `"}`,
			"snapname=" + strings.Repeat("a", proxmox.SnapshotNamePrefixMaxLen) + "-20260926-020000", "/qemu/100/"},
		{"the auto-generated fallback", "vm", `{}`, "snapname=auto-20260926-020000", "/qemu/100/"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			srv, seen := newPVEStub(t)
			s := &Scheduler{}
			task := db.ScheduledTask{
				ResourceType: tt.resourceType,
				ResourceID:   "100",
				Node:         "pve-01",
				Action:       "snapshot",
				Params:       []byte(tt.params),
			}

			if _, err := s.executeSnapshot(context.Background(), newStubPVEClient(t, srv.URL), task, runAt); err != nil {
				t.Fatalf("executeSnapshot(%s) = %v, want nil; Proxmox accepts this name", tt.params, err)
			}
			if len(*seen) != 1 {
				t.Fatalf("executeSnapshot(%s) issued %d requests %v, want exactly 1",
					tt.params, len(*seen), *seen)
			}
			// HasSuffix, not Contains: the snapname is the last thing the stub
			// records, and a Contains would let a longer name that merely
			// starts with the expected one through.
			if !strings.HasSuffix((*seen)[0], tt.wantSnapPart) {
				t.Errorf("request = %q, want it to carry %q", (*seen)[0], tt.wantSnapPart)
			}
			if !strings.Contains((*seen)[0], tt.wantGuestPath) {
				t.Errorf("resource_type %q dispatched to %q, want the %q endpoint — the wire value "+
					"reached the wrong guest family", tt.resourceType, (*seen)[0], tt.wantGuestPath)
			}
		})
	}
}

// TestExecuteTask_RefusesANodeTheClusterDoesNotHold holds a scheduled run to
// the node-membership check. task.Node is what a caller named at creation, and
// both actions send it to Proxmox as /nodes/{node}/…, which pveproxy resolves
// and dials whatever it names — so a run for a node the cluster does not hold
// (a row that predates the API's own check) must fail with the reason where
// the operator reads it, and send nothing. A failed lookup is a failure too,
// never a member, and its database error stays out of last_error.
func TestExecuteTask_RefusesANodeTheClusterDoesNotHold(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name      string
		recorder  *taskRunRecorder
		wantError string
	}{
		{
			name:      "an address the cluster does not hold",
			recorder:  &taskRunRecorder{strangers: []string{"192.0.2.10"}},
			wantError: `node "192.0.2.10" is not one of this cluster's nodes; it was not contacted`,
		},
		{
			name:      "a lookup that fails",
			recorder:  &taskRunRecorder{nodeLookupErr: errors.New("connection refused")},
			wantError: `could not confirm node "192.0.2.10" is one of this cluster's nodes; it was not contacted`,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			srv, seen := newPVEStubAnswering(t, http.StatusOK, upidBody(rebootUPID))
			s := newRecordingScheduler(tt.recorder)
			task := db.ScheduledTask{
				ID:           uuid.New(),
				ClusterID:    uuid.New(),
				ResourceType: "vm",
				ResourceID:   "100",
				Node:         "192.0.2.10",
				Action:       "reboot",
				Schedule:     "0 2 * * *",
				Params:       []byte(`{}`),
			}
			s.executeTask(context.Background(), newStubPVEClient(t, srv.URL), task)

			if len(*seen) != 0 {
				t.Errorf("the run sent %v to Proxmox for a node it could not confirm", *seen)
			}
			if want := []string{task.ClusterID.String() + "/" + task.Node}; !slices.Equal(tt.recorder.nodeLookups, want) {
				t.Errorf("asked about %v, want exactly the task's node in the task's cluster %v", tt.recorder.nodeLookups, want)
			}
			write := tt.recorder.onlyWrite(t)
			if status, _ := write.text(t, "last_status"); status != runStatusFailed {
				t.Errorf("last_status = %q, want %q", status, runStatusFailed)
			}
			if msg, valid := write.text(t, "last_error"); !valid || msg != tt.wantError {
				t.Errorf("last_error = %q (valid %v), want %q", msg, valid, tt.wantError)
			}
			if tt.recorder.historyInserts != 0 {
				t.Errorf("recorded %d task_history rows for a run that started nothing", tt.recorder.historyInserts)
			}
		})
	}
}

// TestCVEScanDueKeepsTheSchedule replays a week of CVEScanTick ticks, each
// scan's row landing a few seconds after the tick that started it, and counts
// the scans every interval the schedule card offers. A 6-hour tick with a
// strict comparison ran a 24-hour schedule every 30 hours and an hourly one
// every 6.
func TestCVEScanDueKeepsTheSchedule(t *testing.T) {
	t.Parallel()
	const week, rowLag = 168 * time.Hour, 5 * time.Second
	start := time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)
	for _, hours := range []int{1, 6, 12, 24, 48} {
		interval := time.Duration(hours) * time.Hour
		last, scans := start.Add(rowLag), 1
		for now := start.Add(CVEScanTick); now.Before(start.Add(week)); now = now.Add(CVEScanTick) {
			if cveScanDue(now, last, interval) {
				last, scans = now.Add(rowLag), scans+1
			}
		}
		if want := (168 + hours - 1) / hours; scans != want {
			t.Errorf("every %dh: %d scans in a week, want %d", hours, scans, want)
		}
	}
}

// TestRunSessionRetention_DeletesTheExpiredSessions: the hourly job sends the
// delete of expired session rows, which had no caller and so never ran.
func TestRunSessionRetention_DeletesTheExpiredSessions(t *testing.T) {
	t.Parallel()
	recorder := &taskRunRecorder{}
	newRecordingScheduler(recorder).RunSessionRetention(context.Background())
	if recorder.err != nil || recorder.sessionPurges != 1 {
		t.Fatalf("DeleteExpiredSessions sent %d times, want once (recorder error: %v)", recorder.sessionPurges, recorder.err)
	}
}

// TestRunPendingAccountCleanup_AuditsEachRemovalAsRoutine: one audit row per account the
// statement deleted, kept out of the activity feed.
func TestRunPendingAccountCleanup_AuditsEachRemovalAsRoutine(t *testing.T) {
	t.Parallel()
	recorder := &taskRunRecorder{pendingRemoved: []uuid.UUID{uuid.New(), uuid.New()}}
	s := newRecordingScheduler(recorder)
	s.inTx = func(_ context.Context, fn func(*db.Queries) error) error { return fn(s.queries) }
	s.RunPendingAccountCleanup(context.Background())
	if recorder.err != nil || recorder.auditRows != 2 || recorder.routineAudit != 2 {
		t.Fatalf("audit rows %d (routine %d), want 2 routine ones (recorder error: %v)", recorder.auditRows, recorder.routineAudit, recorder.err)
	}
}
