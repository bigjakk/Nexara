package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
	"github.com/bigjakk/nexara/internal/auth"
	"github.com/bigjakk/nexara/internal/crypto"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// This file keeps the REAL POST .../backup-jobs/:job_id/run declaration, its
// permission, the real BackupHandler.RunBackupJob and the real proxmox.Client
// together, with stand-ins only at the two edges: Proxmox and the database. It
// is where "every task a run starts is tracked, on its own node" is proven —
// the per-function TrackTask guard (tracktask_guard_test.go) cannot count —
// along with the run's summary audit row and the exact answer.

const (
	backupRunEncKey = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	backupRunJobID  = "backup-1a2b3c4d"
	// testTargetClusterID is newPVEStack's second cluster, a cross-cluster move's target.
	testTargetClusterID = "6f1d7c4e-0000-4000-8000-0000000000c2"

	backupRunUPID01 = "UPID:pve-01:0000A1B2:00C0FFEE:66F1A2B3:vzdump:101:user@pam!test:"
	backupRunUPID04 = "UPID:pve-04:0000B3C4:00BADA55:66F1A2B4:vzdump::user@pam!test:"

	// backupRunRefusal is a vzdump parameter rejection, as PVE sends one: a
	// 400 with a per-field map — a certain "no backup started". Its message
	// carries a tab and ends in a newline, as a rejection carrying a die()
	// message does, and parseProxmoxError keeps both: the answer passes them
	// on, and the summary row, which every Viewer reads, must not.
	backupRunRefusal = `{"data":null,"errors":{"storage":"fixture: no such\tstorage\n"}}`
)

// backupRunForbidden is a 403 as pveproxy answers one for a failed permission
// check, and backupRunForbiddenMessage what mapProxmoxError makes of it:
// checkStatus keeps a 403's whole body as its text.
const (
	backupRunForbidden        = `{"data":null,"message":"Permission check failed (/storage/store01, Datastore.AllocateSpace)\n"}`
	backupRunForbiddenMessage = "Proxmox API: start backup on pve-02: forbidden: " + backupRunForbidden
)

// backupRunDoneMessage is what a reply of "done" renders as: the client's
// invalid-response error, through mapProxmoxError's catch-all.
const backupRunDoneMessage = `Proxmox operation failed: invalid response: vzdump on pve-02 answered "done", ` +
	`which is neither a task id nor "OK"`

// backupRunUnsendableMessage is the client's own refusal of the node name
// "a/b", which mapProxmoxError passes on as the caller's bad input.
const backupRunUnsendableMessage = `invalid input: node name "a/b" must not contain a path separator`

var errBackupRunUnexpectedQuery = errors.New("unexpected query")

// backupRunPVE stands in for the cluster: the job read, the node list, and one
// vzdump answer per node — a 200 reply from replies, or anything else from
// answers. A node in neither answers 500 with a message, as a die in vzdump
// does.
type backupRunPVE struct {
	t       *testing.T
	job     string
	nodes   string
	replies map[string]string
	answers map[string]func(http.ResponseWriter)

	// stopListeningAfterNodes closes the listener once GET /nodes has been
	// answered, and that connection with it, so no vzdump POST can connect.
	stopListeningAfterNodes bool

	// created is the form of each job create, in order.
	created []url.Values
	// vzdumpForms is the form of each vzdump POST, in order.
	vzdumpForms []url.Values
	// readTimeout, when set, is the bound the harness gives the handler's reads,
	// so a hung read costs a moment, not the production bound.
	readTimeout time.Duration
	// handle, when set, sees every request first and answers the ones it
	// returns true for: the routes of a test whose handler is not a job's.
	handle func(w http.ResponseWriter, r *http.Request) bool
	// stopPoll, when set, is how long a force restore waits between looks at its stop.
	stopPoll time.Duration
	// listed is the caller's permission list, which a listing filtered by
	// accessibleClusters reads.
	listed []auth.ScopedPermission

	srv    *httptest.Server
	mu     sync.Mutex
	posted []string
	// host is the stand-in's address, the host both ends of every socket
	// share here, which must never reach an answer or an audit row.
	host string
}

func (p *backupRunPVE) serve(t *testing.T) string {
	t.Helper()
	p.t = t
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		write := func(status int, body string) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		}
		if p.handle != nil && p.handle(w, r) {
			return
		}
		switch path := r.URL.Path; {
		case r.Method == http.MethodGet && path == "/api2/json/cluster/backup/"+backupRunJobID:
			write(http.StatusOK, `{"data":`+p.job+`}`)
		case r.Method == http.MethodPut && path == "/api2/json/cluster/backup/"+backupRunJobID:
			write(http.StatusOK, `{"data":null}`)
		case r.Method == http.MethodPost && path == "/api2/json/cluster/backup":
			// A create answers null, not the id it gave the job.
			if err := r.ParseForm(); err != nil {
				p.t.Errorf("stand-in Proxmox: create form: %v", err)
			}
			p.mu.Lock()
			p.created = append(p.created, r.PostForm)
			p.mu.Unlock()
			write(http.StatusOK, `{"data":null}`)
		case r.Method == http.MethodGet && path == "/api2/json/nodes":
			if p.stopListeningAfterNodes {
				w.Header().Set("Connection", "close")
				_ = p.srv.Listener.Close()
			}
			write(http.StatusOK, `{"data":`+p.nodes+`}`)
		case r.Method == http.MethodPost && strings.HasSuffix(path, "/vzdump"):
			node := strings.TrimSuffix(strings.TrimPrefix(path, "/api2/json/nodes/"), "/vzdump")
			_ = r.ParseForm()
			p.mu.Lock()
			p.vzdumpForms = append(p.vzdumpForms, r.PostForm)
			p.posted = append(p.posted, node)
			p.mu.Unlock()
			if reply, ok := p.replies[node]; ok {
				write(http.StatusOK, `{"data":`+reply+`}`)
				return
			}
			if answer, ok := p.answers[node]; ok {
				answer(w)
				return
			}
			write(http.StatusInternalServerError, `{"data":null,"message":"fixture: vzdump died on `+node+`\n"}`)
		default:
			p.t.Errorf("stand-in Proxmox: unexpected %s %s", r.Method, r.URL.RequestURI())
			write(http.StatusNotImplemented, `{"data":null}`)
		}
	}))
	p.srv = srv
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatalf("stand-in URL: %v", err)
	}
	p.host = u.Hostname()
	return srv.URL
}

// createdForms is the form of each job create so far.
func (p *backupRunPVE) createdForms() []url.Values {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.created)
}

func (p *backupRunPVE) postedTo() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := slices.Clone(p.posted)
	slices.Sort(out)
	return out
}

// backupRunStatus answers with a status and a body.
func backupRunStatus(code int, body string) func(http.ResponseWriter) {
	return func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_, _ = w.Write([]byte(body))
	}
}

// backupRunCutOff answers 200 and resets the connection partway through the
// body. The transport's error for that names both ends of the socket —
// "read tcp 127.0.0.1:…->127.0.0.1:…: read: connection reset by peer" — and
// is the error kind the handler must not repeat (the proxmox package's
// TestRunBackupJobSortsEachFailedRequest checks the error is that one).
func backupRunCutOff(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", "100")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`{"data":"UPID:`))
	w.(http.Flusher).Flush()
	conn, _, err := w.(http.Hijacker).Hijack()
	if err != nil {
		panic(err)
	}
	// Long enough for the client to have read the headers, so the reset lands
	// in the body read.
	time.Sleep(200 * time.Millisecond)
	if tcp, ok := conn.(*net.TCPConn); ok {
		_ = tcp.SetLinger(0) // close with a reset, not a FIN
	}
	_ = conn.Close()
}

// backupRunDropped closes the connection without an answer: the request
// arrived, and nothing says what came of it.
func backupRunDropped(w http.ResponseWriter) {
	conn, _, err := w.(http.Hijacker).Hijack()
	if err != nil {
		panic(err)
	}
	_ = conn.Close()
}

type backupRunCacheQueries struct{ cluster, target db.Cluster }

func (q backupRunCacheQueries) GetCluster(_ context.Context, id uuid.UUID) (db.Cluster, error) {
	for _, c := range []db.Cluster{q.cluster, q.target} {
		if c.ID == id {
			return c, nil
		}
	}
	return db.Cluster{}, pgx.ErrNoRows
}

func (backupRunCacheQueries) GetPBSServer(context.Context, uuid.UUID) (db.PbsServer, error) {
	return db.PbsServer{}, pgx.ErrNoRows
}

func (backupRunCacheQueries) ListNodeEndpoints(context.Context, uuid.UUID) ([]db.ListNodeEndpointsRow, error) {
	return nil, nil
}

// backupRunDBTX records the audit inserts (Exec) and the task_history inserts
// (QueryRow), answers the lookups a test names, and fails anything else.
type backupRunDBTX struct {
	mu     sync.Mutex
	audits [][]any
	tasks  [][]any
	other  []string
	// lookups answers a :one query by its sqlc name with the row struct to
	// replay — or, when the value is an error, fails it with that — and lists a
	// :many query with its rows, or fails it with a lone error, for a handler
	// that reads before it writes. Set before any request.
	lookups map[string]any
	lists   map[string][]any
	// asked is the sqlc name of each :one query the handler ran, in order, and
	// askedWith the arguments of the last run of each.
	asked     []string
	askedWith map[string][]any
	// queried is the arguments of the last :many query run, by its sqlc name.
	queried map[string][]any
	// execs names the :exec queries, by their sqlc name, that succeed; executed is each
	// one run, in order. Any other statement but an audit insert fails.
	execs    []string
	executed []string
	// execArgs is the arguments of the last run of each of execs, by name.
	execArgs map[string][]any
}

func (d *backupRunDBTX) Exec(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if name := stmtName(sql); slices.Contains(d.execs, name) {
		d.executed = append(d.executed, name)
		if d.execArgs == nil {
			d.execArgs = map[string][]any{}
		}
		d.execArgs[name] = args
		return pgconn.NewCommandTag("UPDATE 1"), nil
	}
	if !strings.Contains(sql, "INSERT INTO audit_log") {
		d.other = append(d.other, sql)
		return pgconn.CommandTag{}, errBackupRunUnexpectedQuery
	}
	d.audits = append(d.audits, args)
	return pgconn.NewCommandTag("INSERT 0 1"), nil
}

func (d *backupRunDBTX) Query(_ context.Context, sql string, args ...any) (pgx.Rows, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for name, rows := range d.lists {
		if strings.Contains(sql, "-- name: "+name+" :many") {
			if d.queried == nil {
				d.queried = map[string][]any{}
			}
			d.queried[name] = args
			if len(rows) == 1 {
				if err, failed := rows[0].(error); failed {
					return nil, err
				}
			}
			return &metricRows{rows: rows}, nil
		}
	}
	if stmtName(sql) == "ListHeldPortalVMIDs" { // what every create and clone asks: none is kept
		return &metricRows{}, nil
	}
	d.other = append(d.other, sql)
	return nil, errBackupRunUnexpectedQuery
}

// argsOf is what the named single-row query was last asked with, for a test whose handler still
// works in the background.
func (d *backupRunDBTX) argsOf(name string) []any {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.askedWith[name]
}

func (d *backupRunDBTX) QueryRow(_ context.Context, sql string, args ...any) pgx.Row {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.asked = append(d.asked, stmtName(sql))
	if d.askedWith == nil {
		d.askedWith = map[string][]any{}
	}
	d.askedWith[stmtName(sql)] = args
	for name, row := range d.lookups {
		if strings.Contains(sql, "-- name: "+name+" :one") {
			if err, failed := row.(error); failed {
				return failedRow{err}
			}
			return structRow{row}
		}
	}
	if strings.Contains(sql, "INTO task_history") {
		d.tasks = append(d.tasks, args)
	} else {
		d.other = append(d.other, sql)
	}
	// TrackTask discards the returned row, so an empty one is all it needs.
	return backupRunNoRow{}
}

type backupRunNoRow struct{}

func (backupRunNoRow) Scan(...any) error { return pgx.ErrNoRows }

// backupRunTaskRow is one task_history insert, read positionally from
// InsertTaskHistory's arguments: (cluster_id, user_id, upid, description,
// status, node, task_type).
type backupRunTaskRow struct {
	cluster                               uuid.UUID
	upid, description, status, node, kind string
}

// backupRunAuditRow is one audit insert, read positionally from
// InsertAuditLog's: (cluster_id, user_id, resource_type, resource_id, action,
// details, routine).
type backupRunAuditRow struct {
	cluster                          pgtype.UUID
	resourceType, resourceID, action string
	details                          map[string]any
	raw                              string
}

// decodeBackupRunDetails decodes details the way every assertion here reads
// them: UseNumber, so a count reads back as its digits.
func decodeBackupRunDetails(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var out map[string]any
	if err := dec.Decode(&out); err != nil {
		t.Fatalf("not a JSON object (%s): %v", raw, err)
	}
	return out
}

// decodedAudits is every audit insert, read positionally from InsertAuditLog's
// arguments.
func (d *backupRunDBTX) decodedAudits(t *testing.T) []backupRunAuditRow {
	t.Helper()
	rows := make([]backupRunAuditRow, 0, len(d.audits))
	for _, args := range d.audits {
		if len(args) != 7 {
			t.Fatalf("audit insert took %d arguments, want InsertAuditLog's 7", len(args))
		}
		row := backupRunAuditRow{}
		row.cluster, _ = args[0].(pgtype.UUID)
		row.resourceType, _ = args[2].(string)
		row.resourceID, _ = args[3].(string)
		row.action, _ = args[4].(string)
		raw, ok := args[5].(json.RawMessage)
		if !ok {
			t.Fatalf("audit details argument is %T, want json.RawMessage", args[5])
		}
		row.raw = string(raw)
		row.details = decodeBackupRunDetails(t, raw)
		rows = append(rows, row)
	}
	return rows
}

// decodedTasks is every task_history insert, in the order it was made.
func (d *backupRunDBTX) decodedTasks(t *testing.T) []backupRunTaskRow {
	t.Helper()
	rows := make([]backupRunTaskRow, 0, len(d.tasks))
	for _, args := range d.tasks {
		if len(args) != 7 {
			t.Fatalf("task_history insert took %d arguments, want InsertTaskHistory's 7", len(args))
		}
		row := backupRunTaskRow{}
		row.cluster, _ = args[0].(uuid.UUID)
		row.upid, _ = args[2].(string)
		row.description, _ = args[3].(string)
		row.status, _ = args[4].(string)
		row.node, _ = args[5].(string)
		row.kind, _ = args[6].(string)
		rows = append(rows, row)
	}
	return rows
}

// rows returns the task_history rows, and the audit rows split by action:
// TrackTask's per-task backup_job_run rows, and the run's summary rows.
func (d *backupRunDBTX) rows(t *testing.T) (tasks []backupRunTaskRow, taskAudits, summaries []backupRunAuditRow) {
	t.Helper()
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.other) != 0 {
		t.Fatalf("the handler sent statements it has no reason to: %q", d.other)
	}
	tasks = d.decodedTasks(t)
	for _, row := range d.decodedAudits(t) {
		switch row.action {
		case "backup_job_run":
			taskAudits = append(taskAudits, row)
		case "backup_job_run_requested":
			summaries = append(summaries, row)
		default:
			t.Fatalf("an audit row with action %q", row.action)
		}
	}
	// Sorted by node, so the assertions below do not depend on the order the
	// handler happened to record in.
	slices.SortFunc(tasks, func(a, b backupRunTaskRow) int { return strings.Compare(a.node, b.node) })
	slices.SortFunc(taskAudits, func(a, b backupRunAuditRow) int {
		an, _ := a.details["node"].(string)
		bn, _ := b.details["node"].(string)
		return strings.Compare(an, bn)
	})
	return tasks, taskAudits, summaries
}

// newBackupRunApp mounts the real run declaration, gated by its real
// permission, carrying the real handler wired to both stand-ins.
func newBackupRunApp(t *testing.T, pve *backupRunPVE) (*fiber.App, *backupRunDBTX) {
	t.Helper()
	return newBackupJobApp(t, pve, fiber.MethodPost, clusterScope+"/backup-jobs/:job_id/run",
		(*handlers.BackupHandler).RunBackupJob)
}

// newBackupJobApp is newBackupRunApp for any one backup-job declaration and
// its handler method, as a caller who may also stop the guests (a backup with
// no mode may).
func newBackupJobApp(t *testing.T, pve *backupRunPVE, method, path string,
	handler func(*handlers.BackupHandler, fiber.Ctx, *apischema.Params) error) (*fiber.App, *backupRunDBTX) {
	t.Helper()
	return newBackupAppAs(t, pve, grantsOf("manage:backup", "delete:backup", "manage:node", "manage:cluster", "execute:vm", "execute:container"),
		method, path, handler)
}

// newBackupAppAs is newBackupJobApp for a caller holding exactly grants.
func newBackupAppAs(t *testing.T, pve *backupRunPVE, grants map[string]bool, method, path string,
	handler func(*handlers.BackupHandler, fiber.Ctx, *apischema.Params) error) (*fiber.App, *backupRunDBTX) {
	t.Helper()
	return newPVEAppAs(t, pve, grants, method, path, func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
		backup := handlers.NewBackupHandler(q, backupRunEncKey, nil)
		if pve.readTimeout > 0 {
			backup.SetReadTimeout(pve.readTimeout)
		}
		if pve.stopPoll > 0 {
			backup.SetStopPollInterval(pve.stopPoll)
		}
		return func(c fiber.Ctx, p *apischema.Params) error { return handler(backup, c, p) }
	})
}

// newPVEAppAs serves the declared endpoint at method and path with the handler
// bind builds over the recording DB, against the stand-in Proxmox, for a
// caller holding exactly grants.
func newPVEAppAs(t *testing.T, pve *backupRunPVE, grants map[string]bool, method, path string,
	bind func(*db.Queries) func(fiber.Ctx, *apischema.Params) error) (*fiber.App, *backupRunDBTX) {
	t.Helper()
	dbtx, auth := newPVEStack(t, pve, grants)
	e := declaredEndpoint(t, method, path)
	e.Handler = bind(db.New(dbtx))
	// The declared route limiter is one instance for the whole test binary
	// (sharedEndpoints), and a test here is about its handler.
	e.RateLimiter = nil
	return newRegistryApp(t, auth, e), dbtx
}

// newPVEStack is the two stand-ins and the auth middleware that hands a
// handler the client cache pointing at the stand-in Proxmox, for a caller
// holding exactly grants. For a route the registry does not declare.
// target, when given, is a second cluster, testTargetClusterID, at a stand-in of its own.
func newPVEStack(t *testing.T, pve *backupRunPVE, grants map[string]bool, target ...*backupRunPVE) (*backupRunDBTX, fiber.Handler) {
	t.Helper()
	baseURL := pve.serve(t)
	encrypted, err := crypto.Encrypt("token-secret-value", backupRunEncKey)
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	clusters := backupRunCacheQueries{cluster: db.Cluster{
		ID:                   uuid.MustParse(testClusterID),
		Name:                 "cluster01",
		ApiUrl:               baseURL,
		TokenID:              "user@pam!test",
		TokenSecretEncrypted: encrypted,
		IsActive:             true,
	}}
	for _, tp := range target {
		clusters.target = clusters.cluster
		clusters.target.ID, clusters.target.Name, clusters.target.ApiUrl = uuid.MustParse(testTargetClusterID), "cluster02", tp.serve(t)
	}
	cache := proxmox.NewClientCache(clusters, backupRunEncKey, nil, nil)

	// stubAuth sets the user TrackTask and AuditLog need — without one they
	// record nothing, and every "no rows" assertion below would pass for that
	// reason alone.
	authed := stubAuthWith(&stubRBACEngine{grants: grants, listed: pve.listed})
	return &backupRunDBTX{}, func(c fiber.Ctx) error {
		handlers.SetProxmoxCacheLocal(c, cache)
		return authed(c)
	}
}

// runBackupJob sends the run and returns the status and the raw body.
func runBackupJob(t *testing.T, app *fiber.App) (int, []byte) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, backupRoute(clusterScope+"/backup-jobs/:job_id/run"), nil)
	req.Header.Set("X-Test-User", "yes")
	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return resp.StatusCode, body
}

// backupRunOneFailure is the expected summary of a run in which pve-01
// answered that it had nothing to back up and one other node failed: in errors
// when refused is set, in unconfirmed otherwise. Built with json.Marshal
// because the messages it is used for carry quotes and backslashes.
func backupRunOneFailure(node, message string, refused bool) string {
	one := []map[string]string{{"node": node, "message": message}}
	none := []map[string]string{}
	errs, unconfirmed := one, none
	if !refused {
		errs, unconfirmed = none, one
	}
	b, err := json.Marshal(map[string]any{
		"job_id":                backupRunJobID,
		"tasks":                 []any{},
		"skipped":               []string{"pve-01"},
		"errors":                errs,
		"unconfirmed":           unconfirmed,
		"stops_running_backups": false,
	})
	if err != nil {
		panic(err)
	}
	return string(b)
}

// checkBackupRunSummary asserts the one summary row a run that sent anything
// writes: its resource, and details equal to want, key for key.
func checkBackupRunSummary(t *testing.T, summaries []backupRunAuditRow, want string) {
	t.Helper()
	if len(summaries) != 1 {
		t.Fatalf("the run wrote %d summary rows, want exactly 1", len(summaries))
	}
	got := summaries[0]
	clusterID := uuid.MustParse(testClusterID)
	if !got.cluster.Valid || uuid.UUID(got.cluster.Bytes) != clusterID ||
		got.resourceType != "backup" || got.resourceID != backupRunJobID {
		t.Errorf("summary row is (%v, %q, %q), want (%s, backup, %s)",
			got.cluster, got.resourceType, got.resourceID, clusterID, backupRunJobID)
	}
	if wantDetails := decodeBackupRunDetails(t, []byte(want)); !reflect.DeepEqual(got.details, wantDetails) {
		t.Errorf("summary details = %s\nwant %s", got.raw, want)
	}
}

// TestRunBackupJobTracksEveryTaskOnItsOwnNode is the reason the run was
// rebuilt: two nodes start tasks, and each is tracked — audit row,
// task_history row — under its own node and its own UPID, beside nodes that
// had nothing to do, were offline, refused, or did not answer. The run as a
// whole gets one summary row naming every node's outcome, and the answer is
// exact: every list present.
func TestRunBackupJobTracksEveryTaskOnItsOwnNode(t *testing.T) {
	pve := &backupRunPVE{
		job: `{"id":"` + backupRunJobID + `","type":"vzdump","schedule":"sat 02:00","all":1,"storage":"store01"}`,
		nodes: `[
			{"node":"pve-07","status":"online"},
			{"node":"pve-06","status":"online"},
			{"node":"pve-05","status":"online"},
			{"node":"pve-04","status":"online"},
			{"node":"pve-03","status":"offline"},
			{"node":"pve-02","status":"online"},
			{"node":"pve-01","status":"online"}
		]`,
		replies: map[string]string{
			"pve-01": `"` + backupRunUPID01 + `"`,
			"pve-02": `"OK"`,
			"pve-04": `"` + backupRunUPID04 + `"`,
		},
		answers: map[string]func(http.ResponseWriter){
			"pve-05": backupRunStatus(http.StatusBadRequest, backupRunRefusal),
			"pve-06": backupRunDropped,
			"pve-07": backupRunCutOff,
		},
	}
	app, dbtx := newBackupRunApp(t, pve)
	status, body := runBackupJob(t, app)
	if status != fiber.StatusOK {
		t.Fatalf("status = %d (%s), want 200 — two tasks are running", status, body)
	}
	if got, want := pve.postedTo(), []string{"pve-01", "pve-02", "pve-04", "pve-05", "pve-06", "pve-07"}; !slices.Equal(got, want) {
		t.Fatalf("vzdump was posted to %v, want %v", got, want)
	}

	wantBody := `{"tasks":[{"node":"pve-01","upid":"` + backupRunUPID01 + `"},{"node":"pve-04","upid":"` +
		backupRunUPID04 + `"}],"skipped":["pve-02"],"errors":[` +
		`{"node":"pve-03","message":"node is not online (Proxmox reports it as offline)"},` +
		`{"node":"pve-05","message":"storage: fixture: no such storage"}],` +
		`"unconfirmed":[{"node":"pve-06","message":"Failed to connect to Proxmox"},` +
		`{"node":"pve-07","message":"the answer from Proxmox could not be read"}],` +
		`"stops_running_backups":false}`
	if string(body) != wantBody {
		t.Errorf("answer = %s\nwant %s", body, wantBody)
	}

	tasks, taskAudits, summaries := dbtx.rows(t)
	clusterID := uuid.MustParse(testClusterID)
	wantTasks := []backupRunTaskRow{
		{clusterID, backupRunUPID01, "Run backup job " + backupRunJobID + " on pve-01", "running", "pve-01", "vzdump"},
		{clusterID, backupRunUPID04, "Run backup job " + backupRunJobID + " on pve-04", "running", "pve-04", "vzdump"},
	}
	if !reflect.DeepEqual(tasks, wantTasks) {
		t.Errorf("task_history rows = %+v\nwant %+v", tasks, wantTasks)
	}

	if len(taskAudits) != 2 {
		t.Fatalf("the run wrote %d task audit rows, want one per task started (2)", len(taskAudits))
	}
	for i, want := range []struct {
		node, upid string
		vmid       any
	}{
		// vzdump names the one guest a single-guest task backs up in the UPID's
		// id field, and TrackTask lifts it into the row; pve-04's task names
		// none, so its row carries none.
		{"pve-01", backupRunUPID01, json.Number("101")},
		{"pve-04", backupRunUPID04, nil},
	} {
		got := taskAudits[i]
		if !got.cluster.Valid || uuid.UUID(got.cluster.Bytes) != clusterID ||
			got.resourceType != "backup" || got.resourceID != backupRunJobID {
			t.Errorf("task audit row %d = (%v, %q, %q), want (%s, backup, %s)",
				i, got.cluster, got.resourceType, got.resourceID, clusterID, backupRunJobID)
		}
		wantDetails := map[string]any{"upid": want.upid, "node": want.node, "job_id": backupRunJobID}
		if want.vmid != nil {
			wantDetails["vmid"] = want.vmid
		}
		if !reflect.DeepEqual(got.details, wantDetails) {
			t.Errorf("task audit row %d details = %v, want %v", i, got.details, wantDetails)
		}
	}

	checkBackupRunSummary(t, summaries, `{
		"job_id": "`+backupRunJobID+`",
		"tasks": [{"node":"pve-01","upid":"`+backupRunUPID01+`"},{"node":"pve-04","upid":"`+backupRunUPID04+`"}],
		"skipped": ["pve-02"],
		"errors": [
			{"node":"pve-03","message":"node is not online (Proxmox reports it as offline)"},
			{"node":"pve-05","message":"storage: fixture: no such storage"}
		],
		"unconfirmed": [
			{"node":"pve-06","message":"Failed to connect to Proxmox"},
			{"node":"pve-07","message":"the answer from Proxmox could not be read"}
		],
		"stops_running_backups": false
	}`)

	// Both ends of the socket are in the transport errors the dropped and the
	// cut-off connections produced; neither may reach the answer or the row a
	// Viewer reads.
	if strings.Contains(string(body), pve.host) || strings.Contains(summaries[0].raw, pve.host) {
		t.Errorf("the stand-in's address %s leaked into the answer or the summary row", pve.host)
	}
}

// TestRunBackupJobAnswersEveryListEvenWhenEmpty: an all-guests job that
// starts a task on every node has nothing to put in the other lists, and each
// of them must still be [] — the SPA reads their lengths while backups run.
func TestRunBackupJobAnswersEveryListEvenWhenEmpty(t *testing.T) {
	pve := &backupRunPVE{
		job:     `{"id":"` + backupRunJobID + `","all":1}`,
		nodes:   `[{"node":"pve-01","status":"online"}]`,
		replies: map[string]string{"pve-01": `"` + backupRunUPID01 + `"`},
	}
	app, dbtx := newBackupRunApp(t, pve)
	status, body := runBackupJob(t, app)
	if status != fiber.StatusOK {
		t.Fatalf("status = %d (%s), want 200", status, body)
	}
	want := `{"tasks":[{"node":"pve-01","upid":"` + backupRunUPID01 + `"}],"skipped":[],"errors":[],` +
		`"unconfirmed":[],"stops_running_backups":false}`
	if string(body) != want {
		t.Errorf("answer = %s\nwant %s", body, want)
	}
	_, _, summaries := dbtx.rows(t)
	checkBackupRunSummary(t, summaries, `{"job_id":"`+backupRunJobID+`","tasks":[{"node":"pve-01","upid":"`+
		backupRunUPID01+`"}],"skipped":[],"errors":[],"unconfirmed":[],"stops_running_backups":false}`)
}

// TestRunBackupJobWithNoTaskAnswersByWhatHappened covers every answer that
// confirms no task. Each says what happened in its own status and words, and
// each run that sent vzdump anything leaves exactly one summary row.
func TestRunBackupJobWithNoTaskAnswersByWhatHappened(t *testing.T) {
	const twoOnline = `[{"node":"pve-01","status":"online"},{"node":"pve-02","status":"online"}]`
	for _, tc := range []struct {
		name                    string
		job, nodes              string
		replies                 map[string]string
		answers                 map[string]func(http.ResponseWriter)
		stopListeningAfterNodes bool
		wantStatus              int
		wantPosted              []string
		// wantBody is the full body of a 200.
		wantBody string
		// wantInMessage and wantNotInMessage are fragments of the error
		// envelope's message.
		wantInMessage, wantNotInMessage []string
		// wantSummary is the summary row's details, or "" for no row at all.
		wantSummary string
	}{
		{
			// Every node answered that it holds none of the job's guests: a
			// 200, recorded, because Proxmox was asked.
			name:       "nothing to back up anywhere",
			job:        `{"id":"` + backupRunJobID + `","pool":"pool01"}`,
			nodes:      twoOnline,
			replies:    map[string]string{"pve-01": `"OK"`, "pve-02": `"OK"`},
			wantStatus: fiber.StatusOK,
			wantPosted: []string{"pve-01", "pve-02"},
			wantBody: `{"tasks":[],"skipped":["pve-01","pve-02"],"errors":[],"unconfirmed":[],` +
				`"stops_running_backups":false}`,
			wantSummary: `{"job_id":"` + backupRunJobID + `","tasks":[],"skipped":["pve-01","pve-02"],` +
				`"errors":[],"unconfirmed":[],"stops_running_backups":false}`,
		},
		{
			// The same, with stop set: vzdump stopped any backup running on
			// both nodes before it answered "OK", so the answer and the row
			// must not read as "nothing happened".
			name:       "nothing to back up, with stop set",
			job:        `{"id":"` + backupRunJobID + `","pool":"pool01","stop":1}`,
			nodes:      twoOnline,
			replies:    map[string]string{"pve-01": `"OK"`, "pve-02": `"OK"`},
			wantStatus: fiber.StatusOK,
			wantPosted: []string{"pve-01", "pve-02"},
			wantBody: `{"tasks":[],"skipped":["pve-01","pve-02"],"errors":[],"unconfirmed":[],` +
				`"stops_running_backups":true}`,
			wantSummary: `{"job_id":"` + backupRunJobID + `","tasks":[],"skipped":["pve-01","pve-02"],` +
				`"errors":[],"unconfirmed":[],"stops_running_backups":true}`,
		},
		{
			// Certain failures only: "started no backup" is true, and says so.
			name:       "a node refused and one is offline",
			job:        `{"id":"` + backupRunJobID + `","vmid":"101"}`,
			nodes:      `[{"node":"pve-01","status":"online"},{"node":"pve-02","status":"online"},{"node":"pve-03","status":"offline"}]`,
			replies:    map[string]string{"pve-01": `"OK"`},
			answers:    map[string]func(http.ResponseWriter){"pve-02": backupRunStatus(http.StatusBadRequest, backupRunRefusal)},
			wantStatus: fiber.StatusBadGateway,
			wantPosted: []string{"pve-01", "pve-02"},
			wantInMessage: []string{
				"Backup job " + backupRunJobID + " started no backup.",
				"Could not start on pve-02: storage: fixture: no such storage; " +
					"pve-03: node is not online (Proxmox reports it as offline)",
			},
			wantNotInMessage: []string{"check the task list", "stop set"},
			wantSummary: `{"job_id":"` + backupRunJobID + `","tasks":[],"skipped":["pve-01"],"errors":[` +
				`{"node":"pve-02","message":"storage: fixture: no such storage"},` +
				`{"node":"pve-03","message":"node is not online (Proxmox reports it as offline)"}],` +
				`"unconfirmed":[],"stops_running_backups":false}`,
		},
		{
			// With stop set, the node that answered "OK" had any running backup
			// stopped, and the message says so.
			name:       "a node refused, with stop set",
			job:        `{"id":"` + backupRunJobID + `","vmid":"101","stop":1}`,
			nodes:      twoOnline,
			replies:    map[string]string{"pve-01": `"OK"`},
			answers:    map[string]func(http.ResponseWriter){"pve-02": backupRunStatus(http.StatusBadRequest, backupRunRefusal)},
			wantStatus: fiber.StatusBadGateway,
			wantPosted: []string{"pve-01", "pve-02"},
			wantInMessage: []string{
				"started no backup.",
				"The job has stop set, so vzdump stopped any backup already running on pve-01",
				// pve-02 refused, and a refusal can come after the stop.
				"With stop set, vzdump may also have stopped a backup already running on a node it " +
					"refused afterwards.",
			},
			wantSummary: `{"job_id":"` + backupRunJobID + `","tasks":[],"skipped":["pve-01"],"errors":[` +
				`{"node":"pve-02","message":"storage: fixture: no such storage"}],` +
				`"unconfirmed":[],"stops_running_backups":true}`,
		},
		{
			// The request reached pve-02 and the answer was lost: a backup may
			// be running there, so the message must not say none started — and
			// the transport error's address must not reach anyone.
			name:       "a node did not answer",
			job:        `{"id":"` + backupRunJobID + `","vmid":"101"}`,
			nodes:      twoOnline,
			replies:    map[string]string{"pve-01": `"OK"`},
			answers:    map[string]func(http.ResponseWriter){"pve-02": backupRunDropped},
			wantStatus: fiber.StatusBadGateway,
			wantPosted: []string{"pve-01", "pve-02"},
			wantInMessage: []string{
				"did not confirm that any backup started — check the task list before running it again.",
				"Unconfirmed on pve-02: Failed to connect to Proxmox",
			},
			wantNotInMessage: []string{"started no backup", "Could not start"},
			wantSummary: `{"job_id":"` + backupRunJobID + `","tasks":[],"skipped":["pve-01"],"errors":[],` +
				`"unconfirmed":[{"node":"pve-02","message":"Failed to connect to Proxmox"}],` +
				`"stops_running_backups":false}`,
		},
		{
			// The headers arrived and the body did not: a backup may well be
			// running, and the transport's error names both ends of the
			// socket, so the node gets a fixed sentence instead.
			name:       "an answer cut off mid-body",
			job:        `{"id":"` + backupRunJobID + `","vmid":"101"}`,
			nodes:      `[{"node":"pve-01","status":"online"}]`,
			answers:    map[string]func(http.ResponseWriter){"pve-01": backupRunCutOff},
			wantStatus: fiber.StatusBadGateway,
			wantPosted: []string{"pve-01"},
			wantInMessage: []string{
				"did not confirm that any backup started — check the task list before running it again.",
				"Unconfirmed on pve-01: the answer from Proxmox could not be read.",
			},
			wantSummary: `{"job_id":"` + backupRunJobID + `","tasks":[],"skipped":[],"errors":[],` +
				`"unconfirmed":[{"node":"pve-01","message":"the answer from Proxmox could not be read"}],` +
				`"stops_running_backups":false}`,
		},
		{
			// The POST could not even connect: nothing left Nexara, so nothing
			// started for certain, there is no task list to check, and there is
			// no action against Proxmox to record.
			name:                    "a node that could not be connected to",
			job:                     `{"id":"` + backupRunJobID + `","vmid":"101"}`,
			nodes:                   `[{"node":"pve-01","status":"online"}]`,
			replies:                 map[string]string{"pve-01": `"` + backupRunUPID01 + `"`},
			stopListeningAfterNodes: true,
			wantStatus:              fiber.StatusBadGateway,
			wantPosted:              []string{},
			wantInMessage: []string{
				"Backup job " + backupRunJobID + " started no backup. Could not start on pve-01: Failed to connect to Proxmox",
			},
			wantNotInMessage: []string{"check the task list"},
		},
		{
			// pveproxy's own failure statuses carry their reason in the status
			// line alone, so the message says what is known rather than
			// nothing.
			name:       "a proxy status with no body",
			job:        `{"id":"` + backupRunJobID + `","vmid":"101"}`,
			nodes:      `[{"node":"pve-01","status":"online"}]`,
			answers:    map[string]func(http.ResponseWriter){"pve-01": backupRunStatus(596, "")},
			wantStatus: fiber.StatusBadGateway,
			wantPosted: []string{"pve-01"},
			wantInMessage: []string{
				"Unconfirmed on pve-01: Proxmox answered with status 596 and no message",
			},
			wantSummary: `{"job_id":"` + backupRunJobID + `","tasks":[],"skipped":[],"errors":[],` +
				`"unconfirmed":[{"node":"pve-01","message":"Proxmox answered with status 596 and no message"}],` +
				`"stops_running_backups":false}`,
		},
		{
			// The offline node's name was never checked — nothing was sent to
			// it — so the summary row, which every Viewer reads, cleans it.
			name:       "an offline node whose name carries a control character",
			job:        `{"id":"` + backupRunJobID + `","vmid":"101"}`,
			nodes:      `[{"node":"pve-0\u001b1","status":"offline"},{"node":"pve-01","status":"online"}]`,
			replies:    map[string]string{"pve-01": `"OK"`},
			wantStatus: fiber.StatusBadGateway,
			wantPosted: []string{"pve-01"},
			wantSummary: `{"job_id":"` + backupRunJobID + `","tasks":[],"skipped":["pve-01"],"errors":[` +
				`{"node":"pve-0 1","message":"node is not online (Proxmox reports it as offline)"}],` +
				`"unconfirmed":[],"stops_running_backups":false}`,
		},
		// One case per error kind backupJobRunFailureMessage lets through to
		// mapProxmoxError, each reaching the answer and the summary row as
		// that renders it, not as the fixed sentence for an unknown kind. A
		// 400 (the refusal fixture), a failed connection and a 596 are pinned
		// above.
		{
			// The likeliest real failure of a Run now: PVE's storage
			// permission check. checkStatus keeps a 403's body as its text.
			name:       "a node Proxmox refused with a 403",
			job:        `{"id":"` + backupRunJobID + `","vmid":"101"}`,
			nodes:      twoOnline,
			replies:    map[string]string{"pve-01": `"OK"`},
			answers:    map[string]func(http.ResponseWriter){"pve-02": backupRunStatus(http.StatusForbidden, backupRunForbidden)},
			wantStatus: fiber.StatusBadGateway,
			wantPosted: []string{"pve-01", "pve-02"},
			wantInMessage: []string{
				"started no backup. Could not start on pve-02: " + backupRunForbiddenMessage,
			},
			wantSummary: backupRunOneFailure("pve-02", backupRunForbiddenMessage, true),
		},
		{
			name:          "a node that answered 404",
			job:           `{"id":"` + backupRunJobID + `","vmid":"101"}`,
			nodes:         twoOnline,
			replies:       map[string]string{"pve-01": `"OK"`},
			answers:       map[string]func(http.ResponseWriter){"pve-02": backupRunStatus(http.StatusNotFound, `{"data":null}`)},
			wantStatus:    fiber.StatusBadGateway,
			wantPosted:    []string{"pve-01", "pve-02"},
			wantInMessage: []string{"started no backup. Could not start on pve-02: Resource not found on Proxmox."},
			wantSummary:   backupRunOneFailure("pve-02", "Resource not found on Proxmox", true),
		},
		{
			// Neither a task nor "OK": an invalid response, and unconfirmed.
			name:       "a node that answered neither a task nor OK",
			job:        `{"id":"` + backupRunJobID + `","vmid":"101"}`,
			nodes:      twoOnline,
			replies:    map[string]string{"pve-01": `"OK"`, "pve-02": `"done"`},
			wantStatus: fiber.StatusBadGateway,
			wantPosted: []string{"pve-01", "pve-02"},
			wantInMessage: []string{
				"did not confirm that any backup started",
				"Unconfirmed on pve-02: " + backupRunDoneMessage,
			},
			wantSummary: backupRunOneFailure("pve-02", backupRunDoneMessage, false),
		},
		{
			// A name the client would not put in a path: nothing was sent to
			// it, so "the answer could not be read" would be false as well as
			// unhelpful. pve-01 was asked, so the run has a row.
			name:       "a node whose name cannot be sent",
			job:        `{"id":"` + backupRunJobID + `","vmid":"101"}`,
			nodes:      `[{"node":"pve-01","status":"online"},{"node":"a/b","status":"online"}]`,
			replies:    map[string]string{"pve-01": `"OK"`, "a/b": `"` + backupRunUPID04 + `"`},
			wantStatus: fiber.StatusBadGateway,
			wantPosted: []string{"pve-01"},
			wantInMessage: []string{
				"started no backup. Could not start on a/b: " + backupRunUnsendableMessage,
			},
			wantSummary: backupRunOneFailure("a/b", backupRunUnsendableMessage, true),
		},
		{
			// Every node offline: nothing was sent, so there is nothing to
			// record — but it is still not a success.
			name:          "every node offline",
			job:           `{"id":"` + backupRunJobID + `","vmid":"101"}`,
			nodes:         `[{"node":"pve-01","status":"offline"}]`,
			wantStatus:    fiber.StatusBadGateway,
			wantPosted:    []string{},
			wantInMessage: []string{"started no backup. Could not start on pve-01: node is not online"},
		},
		{
			// Pinned to a node that is down: refused before anything is sent,
			// as the Proxmox GUI refuses it, and nothing is recorded.
			name:       "the job's node is offline",
			job:        `{"id":"` + backupRunJobID + `","vmid":"101","node":"pve-03"}`,
			nodes:      `[{"node":"pve-01","status":"online"},{"node":"pve-03","status":"offline"}]`,
			replies:    map[string]string{"pve-01": `"` + backupRunUPID01 + `"`, "pve-03": `"` + backupRunUPID04 + `"`},
			wantStatus: fiber.StatusConflict,
			wantPosted: []string{},
			wantInMessage: []string{
				"runs only on node pve-03, which is not online (Proxmox reports it as offline)",
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pve := &backupRunPVE{job: tc.job, nodes: tc.nodes, replies: tc.replies, answers: tc.answers,
				stopListeningAfterNodes: tc.stopListeningAfterNodes}
			app, dbtx := newBackupRunApp(t, pve)
			// The jobs name no mode, so the handler reads the kind of the guest they list.
			dbtx.lookups = map[string]any{"GetVMByClusterAndVmid": db.Vm{Vmid: 101, Type: "qemu"}}
			status, body := runBackupJob(t, app)
			if status != tc.wantStatus {
				t.Fatalf("status = %d (%s), want %d", status, body, tc.wantStatus)
			}
			if got := pve.postedTo(); !slices.Equal(got, tc.wantPosted) {
				t.Errorf("vzdump was posted to %v, want %v", got, tc.wantPosted)
			}
			if tc.wantBody != "" {
				if string(body) != tc.wantBody {
					t.Errorf("answer = %s\nwant %s", body, tc.wantBody)
				}
			} else {
				var env ErrorResponse
				if err := json.Unmarshal(body, &env); err != nil {
					t.Fatalf("the answer is not an error envelope (%s): %v", body, err)
				}
				for _, frag := range tc.wantInMessage {
					if !strings.Contains(env.Message, frag) {
						t.Errorf("message %q does not say %q", env.Message, frag)
					}
				}
				for _, frag := range tc.wantNotInMessage {
					if strings.Contains(env.Message, frag) {
						t.Errorf("message %q says %q", env.Message, frag)
					}
				}
			}
			tasks, taskAudits, summaries := dbtx.rows(t)
			if len(tasks) != 0 || len(taskAudits) != 0 {
				t.Errorf("a run that confirmed no task tracked %+v, %+v", tasks, taskAudits)
			}
			if tc.wantSummary == "" {
				if len(summaries) != 0 {
					t.Errorf("a run that sent nothing wrote summary rows %+v", summaries)
				}
				return
			}
			checkBackupRunSummary(t, summaries, tc.wantSummary)
			if strings.Contains(string(body), pve.host) || strings.Contains(summaries[0].raw, pve.host) {
				t.Errorf("the stand-in's address %s leaked into the answer or the summary row", pve.host)
			}
		})
	}
}

// A one-off backup records a task only for a reply that is one: vzdump's "OK"
// (the guest is not on that node) or any other non-UPID reply is audited and
// answered as an error, and never stored as a task id.
func TestTriggerBackupTracksOnlyATaskID(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, reply, outcome string
		status               int
		body                 string // extra keys; empty is the default storage
	}{
		{"a task id is tracked", `"` + backupRunUPID01 + `"`, "", fiber.StatusOK, ""},
		{"OK started nothing", `"OK"`, "nothing_to_back_up", fiber.StatusConflict, ""},
		{"OK after stop is a stop, not a failure", `"OK"`, "stop_requested", fiber.StatusOK, `,"stop":true`},
		{"any other reply is unconfirmed", `"done"`, "unconfirmed", fiber.StatusBadGateway, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pve := &backupRunPVE{replies: map[string]string{"pve-01": tt.reply}}
			app, dbtx := newBackupJobApp(t, pve, fiber.MethodPost, clusterScope+"/backup", (*handlers.BackupHandler).TriggerBackup)
			req := httptest.NewRequest(http.MethodPost, backupRoute(clusterScope+"/backup"),
				strings.NewReader(`{"vmid":"101","node":"pve-01","storage":"store01"`+tt.body+`}`))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Test-User", "yes")
			resp, err := app.Test(req)
			if err != nil {
				t.Fatalf("app.Test: %v", err)
			}
			_ = resp.Body.Close()
			if resp.StatusCode != tt.status {
				t.Errorf("status = %d, want %d", resp.StatusCode, tt.status)
			}
			tasks, audits := dbtx.decodedTasks(t), dbtx.decodedAudits(t)
			if len(audits) != 1 || audits[0].action != "backup_triggered" {
				t.Fatalf("audit rows = %+v, want one backup_triggered", audits)
			}
			if tt.outcome == "" {
				if len(tasks) != 1 || tasks[0].upid != backupRunUPID01 {
					t.Errorf("tasks = %+v, want the one task", tasks)
				}
				return
			}
			if len(tasks) != 0 || audits[0].details["upid"] != nil || audits[0].details["outcome"] != tt.outcome {
				t.Errorf("tasks = %+v, audit = %s; want no task and outcome %s", tasks, audits[0].raw, tt.outcome)
			}
		})
	}
}

// A one-off backup sends each vzdump option only when the caller gave it (an
// omitted remove prunes, so the UI always sends it). Protected needs a storage,
// and an option the node is known to be too old for is refused before Proxmox
// is asked; a node of no known version is asked. The audit row keeps no notes
// or recipients, only that they were set, and of the other options only names.
func TestTriggerBackupForwardsEachOptionOnlyWhenSet(t *testing.T) {
	t.Parallel()
	const all = `,"storage":"store01","protected":true,"notes-template":"{{guestname}} before the upgrade",` +
		`"notification-mode":"legacy-sendmail","mailto":"alice@example.com","pbs-change-detection-mode":"metadata"`
	tests := []struct {
		name, body, version string
		want                url.Values // the form beyond vmid; nil when nothing may be sent
		audit               map[string]any
	}{
		{"remove false", `,"remove":false`, "", url.Values{"remove": {"0"}}, nil},
		{"remove true", `,"remove":true`, "", url.Values{"remove": {"1"}}, nil},
		{"nothing given", ``, "", url.Values{}, nil},
		{"every option, onto a 9.3 node", all, "pve-manager/9.3.1/1a2b3c4d", url.Values{"storage": {"store01"},
			"protected": {"1"}, "notes-template": {"{{guestname}} before the upgrade"}, "notification-mode": {"legacy-sendmail"},
			"mailto": {"alice@example.com"}, "pbs-change-detection-mode": {"metadata"}},
			map[string]any{"protected": true, "notification_mode": "legacy-sendmail", "pbs_change_detection_mode": "metadata",
				"notes_template_set": true, "mailto_set": true}},
		{"none onto a 9.2.27 node", `,"notification-mode":"none"`, "pve-manager/9.2.27/1a2b3c4d", url.Values{"notification-mode": {"none"}}, nil},
		{"none onto a node of no known version", `,"notification-mode":"none"`, "", url.Values{"notification-mode": {"none"}}, nil},
		{"protected without a storage", `,"protected":true`, "", nil, nil},
		{"none onto a 9.2.26 node", `,"notification-mode":"none"`, "pve-manager/9.2.26/1a2b3c4d", nil, nil},
		{"notification-mode onto an 8.0 node", `,"notification-mode":"auto"`, "pve-manager/8.0.4/1a2b3c4d", nil, nil},
		{"change detection onto an 8.2.3 node", `,"pbs-change-detection-mode":"data"`, "pve-manager/8.2.3/1a2b3c4d", nil, nil},
		{"vzdump's other options, onto an 8.1.11 node", `,"bwlimit":10240,"ionice":7,"zstd":1,"pigz":2,"lockwait":30,` +
			`"stopwait":5,"exclude-path":["/tmp/hz","/var/log/hz"],"stdexcludes":false,"fleecing":"enabled=1,storage=store02",` +
			`"performance":"max-workers=8","prune-backups":"keep-all=1","mailnotification":"failure"`, "pve-manager/8.1.11/1a2b3c4d",
			url.Values{"bwlimit": {"10240"}, "ionice": {"7"}, "zstd": {"1"}, "pigz": {"2"}, "lockwait": {"30"}, "stopwait": {"5"},
				"exclude-path": {"/tmp/hz", "/var/log/hz"}, "stdexcludes": {"0"}, "fleecing": {"enabled=1,storage=store02"},
				"performance": {"max-workers=8"}, "prune-backups": {"keep-all=1"}, "mailnotification": {"failure"}},
			map[string]any{"options": []any{"bwlimit", "exclude-path", "fleecing", "ionice", "lockwait", "mailnotification",
				"performance", "pigz", "prune-backups", "stdexcludes", "stopwait", "zstd"}}},
		{"fleecing onto an 8.1.10 node", `,"fleecing":"enabled=1,storage=store02"`, "pve-manager/8.1.10/1a2b3c4d", nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pve := &backupRunPVE{replies: map[string]string{"pve-01": `"` + backupRunUPID01 + `"`}}
			app, dbtx := newBackupJobApp(t, pve, fiber.MethodPost, clusterScope+"/backup", (*handlers.BackupHandler).TriggerBackup)
			dbtx.lookups = map[string]any{"GetNodeByClusterAndName": db.Node{ClusterID: uuid.MustParse(testClusterID),
				Name: "pve-01", PveVersion: tt.version}}
			req := httptest.NewRequest(http.MethodPost, backupRoute(clusterScope+"/backup"),
				strings.NewReader(`{"vmid":"101","node":"pve-01"`+tt.body+`}`))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Test-User", "yes")
			resp, err := app.Test(req)
			if err != nil {
				t.Fatalf("app.Test: %v", err)
			}
			answer, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			pve.mu.Lock()
			forms := slices.Clone(pve.vzdumpForms)
			pve.mu.Unlock()
			if tt.want == nil {
				if resp.StatusCode != fiber.StatusBadRequest || len(forms) != 0 {
					t.Fatalf("status %d (%s), forms %v; want 400 and nothing sent", resp.StatusCode, answer, forms)
				}
				return
			}
			if len(forms) != 1 {
				t.Fatalf("status %d (%s), vzdump forms = %v, want one", resp.StatusCode, answer, forms)
			}
			got := maps.Clone(forms[0])
			delete(got, "vmid")
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("form = %v, want %v", got, tt.want)
			}
			audits := dbtx.decodedAudits(t)
			if len(audits) != 1 || strings.Contains(audits[0].raw, "upgrade") || strings.Contains(audits[0].raw, "alice") ||
				strings.Contains(audits[0].raw, "/tmp/hz") {
				t.Fatalf("audit rows = %+v, want one that keeps neither the notes, the recipients nor the paths", audits)
			}
			for key, want := range tt.audit {
				if !reflect.DeepEqual(audits[0].details[key], want) {
					t.Errorf("audit %s = %v, want %v (%s)", key, audits[0].details[key], want, audits[0].raw)
				}
			}
		})
	}
}

// A one-off backup can select by pool, every guest or all-but, and stop the
// node's running backups first; the vmid-less request reaches vzdump with
// exactly those keys.
func TestTriggerBackupSelectsWithoutAVMID(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, body string
		want       url.Values
	}{
		{"a pool", `"pool":"pool01"`, url.Values{"pool": {"pool01"}}},
		{"all but some", `"all":true,"exclude":"101,102","stop":false`,
			url.Values{"all": {"1"}, "exclude": {"101,102"}, "stop": {"0"}}},
		{"the list stays", `"vmid":"101","stop":true`, url.Values{"vmid": {"101"}, "stop": {"1"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pve := &backupRunPVE{replies: map[string]string{"pve-01": `"` + backupRunUPID01 + `"`}}
			app, _ := newBackupJobApp(t, pve, fiber.MethodPost, clusterScope+"/backup", (*handlers.BackupHandler).TriggerBackup)
			req := httptest.NewRequest(http.MethodPost, backupRoute(clusterScope+"/backup"),
				strings.NewReader(`{"node":"pve-01",`+tt.body+`}`))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Test-User", "yes")
			resp, err := app.Test(req)
			if err != nil {
				t.Fatalf("app.Test: %v", err)
			}
			_ = resp.Body.Close()
			pve.mu.Lock()
			forms := slices.Clone(pve.vzdumpForms)
			pve.mu.Unlock()
			if resp.StatusCode != fiber.StatusOK || len(forms) != 1 || !reflect.DeepEqual(forms[0], tt.want) {
				t.Errorf("status %d, forms %v; want 200 and %v", resp.StatusCode, forms, tt.want)
			}
		})
	}
}

// The defaults route answers the keys Back up now reads, as Proxmox sent them,
// and nothing else of vzdump.conf (its tmpdir, script, ionice and the rest). A
// storage is asked for only when given.
func TestBackupDefaultsAnswerWhatBackUpNowReads(t *testing.T) {
	t.Parallel()
	// The node's answer as PVE/API2/VZDump.pm defaults gives it: read_vzdump_defaults,
	// mailto joined, prune-backups printed as a property string.
	const answer = `{"data":{"storage":"store01","mode":"stop","notification-mode":"auto","mailto":"alice@example.com",` +
		`"notes-template":"{{guestname}}","prune-backups":"keep-daily=7,keep-last=3","remove":1,"compress":"0",` +
		`"tmpdir":"/var/tmp","script":"/usr/local/bin/hook.pl","ionice":7,"bwlimit":0,"lockwait":180,"stopwait":10,` +
		`"performance":{"max-workers":16},"fleecing":{"enabled":0}}}`
	want := map[string]any{"storage": "store01", "mode": "stop", "notification-mode": "auto", "mailto": "alice@example.com",
		"notes-template": "{{guestname}}", "prune-backups": "keep-daily=7,keep-last=3"}
	for _, tt := range []struct{ name, query, asked string }{
		{"for a storage", "?node=pve-01&storage=store01", "storage=store01"},
		{"for the node's default storage", "?node=pve-01", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			asked := []string{}
			pve := &backupRunPVE{handle: func(w http.ResponseWriter, r *http.Request) bool {
				if r.Method != http.MethodGet || r.URL.Path != "/api2/json/nodes/pve-01/vzdump/defaults" {
					return false
				}
				mu.Lock()
				asked = append(asked, r.URL.RawQuery)
				mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(answer))
				return true
			}}
			app, _ := newBackupAppAs(t, pve, grantsOf("view:backup"), fiber.MethodGet, clusterScope+"/backup/defaults",
				(*handlers.BackupHandler).GetBackupDefaults)
			req := httptest.NewRequest(http.MethodGet, backupRoute(clusterScope+"/backup/defaults")+tt.query, nil)
			req.Header.Set("X-Test-User", "yes")
			resp, err := app.Test(req)
			if err != nil {
				t.Fatalf("app.Test: %v", err)
			}
			var got map[string]any
			err = json.NewDecoder(resp.Body).Decode(&got)
			_ = resp.Body.Close()
			if err != nil || resp.StatusCode != http.StatusOK || !reflect.DeepEqual(got, want) {
				t.Fatalf("status %d, answer %v (%v); want 200 and %v", resp.StatusCode, got, err, want)
			}
			mu.Lock()
			defer mu.Unlock()
			if !slices.Equal(asked, []string{tt.asked}) {
				t.Errorf("Proxmox was asked %q, want %q", asked, tt.asked)
			}
		})
	}
}

// The Schedule Simulator's route forwards the schedule and the iterations, and
// no starttime it was not given, and answers Proxmox's events as items, in the
// shape PVE/API2/Cluster/Jobs.pm schedule-analyze returns: timestamp and gmtime.
func TestAnalyzeScheduleForwardsTheSchedule(t *testing.T) {
	t.Parallel()
	const events = `[{"timestamp":1796005800,"utc":"Mon Nov 30 02:30:00 2026"},` +
		`{"timestamp":1796092200,"utc":"Tue Dec  1 02:30:00 2026"}]`
	asked := make(chan url.Values, 1)
	pve := &backupRunPVE{handle: func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method != http.MethodGet || r.URL.Path != "/api2/json/cluster/jobs/schedule-analyze" {
			return false
		}
		asked <- r.URL.Query()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":` + events + `}`))
		return true
	}}
	path := clusterScope + "/jobs/schedule-analyze"
	app, _ := newBackupAppAs(t, pve, grantsOf("view:cluster"), fiber.MethodGet, path, (*handlers.BackupHandler).AnalyzeSchedule)
	query := url.Values{"schedule": {"mon..fri 02:30"}, "iterations": {"2"}}
	req := httptest.NewRequest(http.MethodGet, backupRoute(path)+"?"+query.Encode(), nil)
	req.Header.Set("X-Test-User", "yes")
	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	var body struct {
		Items json.RawMessage `json:"items"`
	}
	err = json.NewDecoder(resp.Body).Decode(&body)
	_ = resp.Body.Close()
	var got, want any
	_ = json.Unmarshal(body.Items, &got)
	_ = json.Unmarshal([]byte(events), &want)
	if err != nil || resp.StatusCode != http.StatusOK || !reflect.DeepEqual(got, want) {
		t.Fatalf("status %d, items %s (%v); want 200 and %s", resp.StatusCode, body.Items, err, events)
	}
	select {
	case sent := <-asked:
		if !reflect.DeepEqual(sent, query) {
			t.Errorf("Proxmox was asked %v, want %v", sent, query)
		}
	default:
		t.Error("Proxmox was never asked")
	}
}
